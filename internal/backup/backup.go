// Package backup creates verifiable tar.gz archives of ServerDeck's own state
// and of explicitly configured project files.
package backup

import (
	"archive/tar"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"time"

	"github.com/DennoDhn/ServerDeck/internal/config"
	"github.com/DennoDhn/ServerDeck/internal/files"
	"github.com/DennoDhn/ServerDeck/internal/fsutil"
	"github.com/DennoDhn/ServerDeck/internal/httpx"
)

const (
	StateSet     = "serverdeck"
	manifestName = "MANIFEST.json"
	format       = "serverdeck.backup/1"
	maxFiles     = 100000
)

type File struct {
	Path   string    `json:"path"`
	Size   int64     `json:"size"`
	Mode   uint32    `json:"mode"`
	Mtime  time.Time `json:"mtime"`
	SHA256 string    `json:"sha256"`
}

type manifest struct {
	Format  string    `json:"format"`
	Set     string    `json:"set"`
	Created time.Time `json:"created"`
	Files   []File    `json:"files"`
}

// Info is stored next to each archive and is what the interface shows.
type Info struct {
	ID          string    `json:"id"`
	Set         string    `json:"set"`
	Created     time.Time `json:"created"`
	Reason      string    `json:"reason"` // manual, schedule, update
	Files       int       `json:"files"`
	Bytes       int64     `json:"bytes"`
	Archive     int64     `json:"archive"`
	SHA256      string    `json:"sha256"`
	Fingerprint string    `json:"fingerprint"`
	Verified    time.Time `json:"verified"`
	Skipped     []string  `json:"skipped,omitempty"`
}

type Manager struct {
	Cfg   *config.Config
	Dir   string
	State string
	Files *files.Manager
	mu    sync.Mutex
}

var idRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}-\d{8}T\d{6}Z-[0-9a-f]{4}$`)

func (m *Manager) archive(id string) string { return filepath.Join(m.Dir, id+".tar.gz") }
func (m *Manager) meta(id string) string    { return filepath.Join(m.Dir, id+".json") }

type source struct {
	root   *os.Root
	name   string // path inside root
	prefix string // path inside the archive
}

func (m *Manager) sources(set string) ([]source, func(), error) {
	var roots []*os.Root
	done := func() {
		for _, r := range roots {
			r.Close()
		}
	}
	open := func(dir string) (*os.Root, error) {
		r, err := os.OpenRoot(dir)
		if err == nil {
			roots = append(roots, r)
		}
		return r, err
	}
	if set == StateSet {
		r, err := open(m.State)
		if err != nil {
			return nil, done, err
		}
		src := []source{{r, ".", "state"}}
		if c, err := open(filepath.Dir(m.Cfg.Path())); err == nil {
			src = append(src, source{c, filepath.Base(m.Cfg.Path()), "config"})
		}
		return src, done, nil
	}
	i := slices.IndexFunc(m.Cfg.Backup.Sets, func(s config.BackupSet) bool { return s.ID == set })
	if i < 0 {
		return nil, done, httpx.NotFound("Diesen Sicherungssatz gibt es nicht.")
	}
	s := m.Cfg.Backup.Sets[i]
	rc, _ := m.Cfg.Root(s.Root)
	r, err := open(rc.Path)
	if err != nil {
		return nil, done, err
	}
	var src []source
	for _, p := range s.Paths {
		src = append(src, source{r, path.Clean(filepath.ToSlash(p)), "files"})
	}
	return src, done, nil
}

type found struct {
	src  source
	path string
	st   fs.FileInfo
}

func collect(ctx context.Context, src []source) (list []found, total int64, skipped []string, fp string, err error) {
	h := sha256.New()
	seen := map[string]bool{}
	for _, s := range src {
		err = fs.WalkDir(s.root.FS(), s.name, func(p string, d fs.DirEntry, err error) error {
			if e := ctx.Err(); e != nil {
				return e
			}
			full := path.Join(s.prefix, p)
			if err != nil {
				if len(skipped) < 100 {
					skipped = append(skipped, full)
				}
				if d != nil && d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				return nil
			}
			if !d.Type().IsRegular() {
				if len(skipped) < 100 {
					skipped = append(skipped, full)
				}
				return nil
			}
			st, err := d.Info()
			if err != nil || seen[full] {
				return nil //nolint:nilerr // vanished while walking
			}
			seen[full] = true
			list, total = append(list, found{s, p, st}), total+st.Size()
			fmt.Fprintf(h, "%q %d %d %o\n", full, st.Size(), st.ModTime().UnixNano(), st.Mode())
			if len(list) > maxFiles {
				return httpx.Errf(413, "too_large", "Der Sicherungssatz enthält mehr als 100.000 Dateien.")
			}
			return nil
		})
		if err != nil {
			return
		}
	}
	return list, total, skipped, hex.EncodeToString(h.Sum(nil)), nil
}

var ErrUnchanged = errors.New("unchanged since the last backup")

// Create writes one archive, verifies it by reading it back and only then
// publishes it and applies the retention rules.
func (m *Manager) Create(ctx context.Context, set, reason string, skipUnchanged bool) (*Info, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	src, done, err := m.sources(set)
	defer done()
	if err != nil {
		return nil, err
	}
	list, total, skipped, fp, err := collect(ctx, src)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, httpx.BadRequest("Der Sicherungssatz enthält keine lesbaren Dateien.")
	}
	have, err := m.list()
	if err != nil {
		return nil, err
	}
	if skipUnchanged {
		if i := slices.IndexFunc(have, func(x Info) bool { return x.Set == set }); i >= 0 && have[i].Fingerprint == fp {
			return &have[i], ErrUnchanged
		}
	}
	// Assume no compression, so that the reserve holds in the worst case.
	if err := m.Files.CheckSpace(m.Dir, total); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	info := &Info{ID: fmt.Sprintf("%s-%s-%s", set, now.Format("20060102T150405Z"), fsutil.RandHex(2)), Set: set,
		Created: now, Reason: reason, Fingerprint: fp, Skipped: skipped}
	tmp := filepath.Join(m.Dir, ".tmp-"+info.ID)
	defer func() { _ = os.Remove(tmp) }()
	if err := m.write(ctx, tmp, info, list); err != nil {
		return nil, err
	}
	if info.SHA256, info.Archive, err = hashFile(tmp); err != nil {
		return nil, err
	}
	if _, err := verify(ctx, tmp); err != nil {
		return nil, fmt.Errorf("verification after writing: %w", err)
	}
	info.Verified = time.Now().UTC()
	if err := os.Rename(tmp, m.archive(info.ID)); err != nil {
		return nil, err
	}
	if err := fsutil.WriteJSON(m.meta(info.ID), info, 0o600); err != nil {
		_ = os.Remove(m.archive(info.ID))
		return nil, err
	}
	m.retain(append([]Info{*info}, have...), info.ID)
	return info, nil
}

func (m *Manager) write(ctx context.Context, name string, info *Info, list []found) error {
	out, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()
	z, _ := gzip.NewWriterLevel(out, gzip.BestSpeed)
	t := tar.NewWriter(z)
	man := manifest{Format: format, Set: info.Set, Created: info.Created, Files: []File{}}
	for _, f := range list {
		if err := ctx.Err(); err != nil {
			return err
		}
		full := path.Join(f.src.prefix, f.path)
		in, err := f.src.root.Open(f.path)
		if err != nil {
			info.Skipped = append(info.Skipped, full)
			continue
		}
		st, err := in.Stat()
		if err != nil || !st.Mode().IsRegular() {
			in.Close()
			info.Skipped = append(info.Skipped, full)
			continue
		}
		h := sha256.New()
		err = t.WriteHeader(&tar.Header{Name: full, Size: st.Size(), Mode: int64(st.Mode().Perm()), ModTime: st.ModTime(), Format: tar.FormatPAX})
		if err == nil {
			// Exactly the announced size, even if the file grows meanwhile.
			_, err = io.CopyN(io.MultiWriter(t, h), in, st.Size())
		}
		in.Close()
		if err != nil {
			return fmt.Errorf("%s: %w", full, err)
		}
		man.Files = append(man.Files, File{full, st.Size(), uint32(st.Mode().Perm()), st.ModTime().UTC(), hex.EncodeToString(h.Sum(nil))})
		info.Files++
		info.Bytes += st.Size()
	}
	b, err := json.Marshal(man)
	if err != nil {
		return err
	}
	if err := t.WriteHeader(&tar.Header{Name: manifestName, Size: int64(len(b)), Mode: 0o600, ModTime: info.Created}); err != nil {
		return err
	}
	_, err = t.Write(b)
	return errors.Join(err, t.Close(), z.Close(), out.Sync())
}

func hashFile(p string) (string, int64, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), n, err
}

// each walks an archive. The manifest comes last and is returned.
func each(name string, fn func(*tar.Header, io.Reader) error) (*manifest, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	t := tar.NewReader(z)
	var man *manifest
	for {
		h, err := t.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if man != nil || h.Typeflag != tar.TypeReg || !fs.ValidPath(h.Name) {
			return nil, fmt.Errorf("unexpected entry %q", h.Name)
		}
		if h.Name == manifestName {
			man = &manifest{}
			if err := json.NewDecoder(io.LimitReader(t, 64<<20)).Decode(man); err != nil {
				return nil, err
			}
			continue
		}
		if err := fn(h, t); err != nil {
			return nil, err
		}
	}
	if man == nil || man.Format != format {
		return nil, errors.New("archive has no valid manifest")
	}
	return man, nil
}

func verify(ctx context.Context, name string) (*manifest, error) {
	sums := map[string]string{}
	man, err := each(name, func(h *tar.Header, r io.Reader) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		s := sha256.New()
		_, err := io.Copy(s, r)
		sums[h.Name] = hex.EncodeToString(s.Sum(nil))
		return err
	})
	if err != nil {
		return nil, err
	}
	if len(sums) != len(man.Files) {
		return nil, errors.New("file count does not match the manifest")
	}
	for _, f := range man.Files {
		if sums[f.Path] != f.SHA256 {
			return nil, fmt.Errorf("checksum mismatch: %s", f.Path)
		}
	}
	return man, nil
}

func (m *Manager) list() ([]Info, error) {
	ms, err := filepath.Glob(filepath.Join(m.Dir, "*.json"))
	out := []Info{}
	for _, p := range ms {
		var i Info
		if b, err := os.ReadFile(p); err == nil && json.Unmarshal(b, &i) == nil && idRe.MatchString(i.ID) {
			out = append(out, i)
		}
	}
	slices.SortFunc(out, func(a, b Info) int { return cmp.Or(b.Created.Compare(a.Created), cmp.Compare(b.ID, a.ID)) })
	return out, err
}

func (m *Manager) List() ([]Info, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.list()
}

func (m *Manager) remove(id string) error {
	return errors.Join(os.Remove(m.archive(id)), os.Remove(m.meta(id)))
}

// retain keeps the newest archives per set and then enforces the total size,
// oldest first. The newest archive of every set always survives.
func (m *Manager) retain(all []Info, keep string) {
	count := map[string]int{}
	var total int64
	for _, i := range all {
		count[i.Set]++
		if n := count[i.Set]; i.ID != keep && n > 1 && (n > m.Cfg.Backup.Keep || total+i.Archive > m.Cfg.Backup.MaxTotalMB<<20) {
			_ = m.remove(i.ID)
			continue
		}
		total += i.Archive
	}
}

var errNoBackup = httpx.NotFound("Diese Sicherung gibt es nicht.")

func (m *Manager) Get(id string) (*Info, error) {
	if !idRe.MatchString(id) {
		return nil, errNoBackup
	}
	b, err := os.ReadFile(m.meta(id))
	if err != nil {
		return nil, errNoBackup
	}
	i := &Info{}
	return i, json.Unmarshal(b, i)
}

func (m *Manager) Delete(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := m.Get(id); err != nil {
		return err
	}
	return m.remove(id)
}

func (m *Manager) Verify(ctx context.Context, id string) (*Info, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	i, _, err := m.check(ctx, id)
	return i, err
}

func (m *Manager) check(ctx context.Context, id string) (*Info, *manifest, error) {
	i, err := m.Get(id)
	if err != nil {
		return nil, nil, err
	}
	damaged := httpx.Conflict("damaged", "Die Sicherung ist beschädigt und kann nicht verwendet werden.")
	s, _, err := hashFile(m.archive(id))
	if err != nil || s != i.SHA256 {
		return nil, nil, damaged
	}
	man, err := verify(ctx, m.archive(id))
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	if err != nil {
		return nil, nil, damaged
	}
	i.Verified = time.Now().UTC()
	return i, man, nil
}

type Change struct {
	Path  string `json:"path"`
	State string `json:"state"` // missing, differs, same, failed
	Error string `json:"error,omitempty"`
}

func (m *Manager) restorable(set string) (string, error) {
	if set == StateSet {
		return "", httpx.Errf(403, "cli_only", "ServerDeck-eigene Daten werden bei gestopptem Dienst über die Kommandozeile zurückgespielt: serverdeck backup restore-state.")
	}
	i := slices.IndexFunc(m.Cfg.Backup.Sets, func(s config.BackupSet) bool { return s.ID == set })
	if i < 0 {
		return "", httpx.Conflict("set_gone", "Der zugehörige Sicherungssatz ist nicht mehr konfiguriert.")
	}
	return m.Cfg.Backup.Sets[i].Root, nil
}

func rel(p string) string { return p[len("files/"):] }

// Preview compares a verified archive with the files as they are now.
func (m *Manager) Preview(ctx context.Context, id string) ([]Change, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	i, man, err := m.check(ctx, id)
	if err != nil {
		return nil, err
	}
	root, err := m.restorable(i.Set)
	if err != nil {
		return nil, err
	}
	out := []Change{}
	for _, f := range man.Files {
		c := Change{Path: rel(f.Path)}
		switch s, err := m.Files.Checksum(ctx, root, c.Path); {
		case err != nil && ctx.Err() != nil:
			return nil, ctx.Err()
		case err != nil:
			c.State = "missing"
		case s == f.SHA256:
			c.State = "same"
		default:
			c.State = "differs"
		}
		out = append(out, c)
	}
	return out, nil
}

// Restore writes the selected files back through the file manager. Every
// replaced file therefore lands in the change history first.
func (m *Manager) Restore(ctx context.Context, id string, paths []string, user string) ([]Change, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	i, _, err := m.check(ctx, id)
	if err != nil {
		return nil, err
	}
	root, err := m.restorable(i.Set)
	if err != nil {
		return nil, err
	}
	want := map[string]bool{}
	for _, p := range paths {
		want[p] = true
	}
	out := []Change{}
	_, err = each(m.archive(id), func(h *tar.Header, r io.Reader) error {
		p := rel(h.Name)
		if !want[p] {
			return nil
		}
		delete(want, p)
		c := Change{Path: p, State: "same"}
		err := m.mkdirs(root, path.Dir(p))
		if err == nil {
			_, err = m.Files.Write(root, p, r, files.WriteOpt{Size: h.Size, Overwrite: true, User: user, Reason: "restore"})
		}
		if err != nil {
			c.State, c.Error = "failed", "Schreiben fehlgeschlagen."
			var e *httpx.Error
			if errors.As(err, &e) {
				c.Error = e.Msg
			}
		}
		out = append(out, c)
		return ctx.Err()
	})
	for p := range want {
		out = append(out, Change{Path: p, State: "failed", Error: "Nicht in der Sicherung enthalten."})
	}
	return out, err
}

func (m *Manager) mkdirs(root, dir string) error {
	if dir == "." {
		return nil
	}
	if err := m.mkdirs(root, path.Dir(dir)); err != nil {
		return err
	}
	err := m.Files.Mkdir(root, dir)
	var e *httpx.Error
	if errors.As(err, &e) && e.Code == "exists" {
		return nil
	}
	return err
}

// ExtractState unpacks a ServerDeck state archive into an empty directory.
// The CLI uses it for disaster recovery while the service is stopped.
func ExtractState(archive, dest string) error {
	man, err := verify(context.Background(), archive)
	if err != nil {
		return err
	}
	if man.Set != StateSet {
		return fmt.Errorf("archive belongs to set %q, not to %q", man.Set, StateSet)
	}
	if err := os.Mkdir(dest, 0o700); err != nil {
		return err
	}
	r, err := os.OpenRoot(dest)
	if err != nil {
		return err
	}
	defer r.Close()
	_, err = each(archive, func(h *tar.Header, src io.Reader) error {
		if err := r.MkdirAll(path.Dir(h.Name), 0o700); err != nil {
			return err
		}
		f, err := r.OpenFile(h.Name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		_, err = io.Copy(f, src)
		return errors.Join(err, f.Sync(), f.Close())
	})
	return err
}

// Run executes the optional schedule until ctx ends. It sleeps until the next
// due time instead of polling.
func (m *Manager) Run(ctx context.Context, report func(set string, i *Info, err error)) {
	s := m.Cfg.Backup.Schedule
	if !s.Enabled {
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Until(Next(time.Now(), s.Time))):
		}
		for _, set := range s.Sets {
			i, err := m.Create(ctx, set, "schedule", true)
			report(set, i, err)
		}
	}
}

// Next returns the first HH:MM after now in local time.
func Next(now time.Time, hhmm string) time.Time {
	t, _ := time.Parse("15:04", hhmm)
	n := time.Date(now.Year(), now.Month(), now.Day(), t.Hour(), t.Minute(), 0, 0, now.Location())
	if !n.After(now) {
		n = time.Date(now.Year(), now.Month(), now.Day()+1, t.Hour(), t.Minute(), 0, 0, now.Location())
	}
	return n
}
