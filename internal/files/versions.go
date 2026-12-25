package files

import (
	"cmp"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/DennoDhn/ServerDeck/internal/config"
	"github.com/DennoDhn/ServerDeck/internal/fsutil"
	"github.com/DennoDhn/ServerDeck/internal/httpx"
)

// Version describes saved previous content of a file.
type Version struct {
	ID     string    `json:"id"`
	Root   string    `json:"root"`
	Path   string    `json:"path"`
	Time   time.Time `json:"time"`
	Size   int64     `json:"size"`
	SHA256 string    `json:"sha256"`
	User   string    `json:"user"`
	Reason string    `json:"reason"` // edit, upload, delete, restore
	Stored int64     `json:"stored"`
}

type versions struct {
	dir      string
	maxTotal int64
	perFile  int
}

var versionRe = regexp.MustCompile(`^[0-9]{19}-[0-9a-f]{8}$`)

func (v *versions) fileDir(root, p string) string {
	h := sha256.Sum256([]byte(p))
	return filepath.Join(v.dir, root, hex.EncodeToString(h[:16]))
}

// save copies the current content of p into the history. If ifSum is set, the
// content must match it; this closes the gap between reading and replacing.
func (m *Manager) save(r *os.Root, rc config.Root, p, user, reason, ifSum string) (string, error) {
	f, st, err := openFile(r, p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	v := m.versions
	if st.Size() > v.maxTotal/2 {
		return "", httpx.Conflict("version_too_large", "Die vorhandene Datei ist zu groß für den Änderungsverlauf und wird deshalb nicht ersetzt. Benenne sie um oder erhöhe limits.versions_mb.")
	}
	if err := m.CheckSpace(v.dir, st.Size()); err != nil {
		return "", err
	}
	dir := v.fileDir(rc.ID, p)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	ver := Version{Root: rc.ID, Path: p, Time: time.Now().UTC(), User: user, Reason: reason}
	// Identical to the newest saved version: nothing to write.
	if ifSum == "" || len(ifSum) == 64 {
		if ver.SHA256, err = sum(f); err != nil {
			return "", translate(err)
		}
		if ifSum != "" && ver.SHA256 != ifSum {
			return "", errChanged
		}
		if have, _ := v.list(rc.ID, p); len(have) > 0 && have[0].SHA256 == ver.SHA256 {
			return have[0].ID, nil
		}
	} else {
		return "", errChanged
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	ver.ID = strings.Join([]string{leftPad(ver.Time.UnixNano()), fsutil.RandHex(4)}, "-")
	blob := filepath.Join(dir, ver.ID+".gz")
	out, err := os.OpenFile(blob, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	z, _ := gzip.NewWriterLevel(out, gzip.BestSpeed)
	ver.Size, err = io.Copy(io.MultiWriter(z, h), f)
	err = errors.Join(err, z.Close(), out.Sync(), out.Close())
	if err == nil && hex.EncodeToString(h.Sum(nil)) != ver.SHA256 {
		err = errChanged
	}
	if err == nil {
		if bs, e := os.Stat(blob); e == nil {
			ver.Stored = bs.Size()
		}
		err = fsutil.WriteJSON(filepath.Join(dir, ver.ID+".json"), ver, 0o600)
	}
	if err != nil {
		_ = os.Remove(blob)
		return "", translate(err)
	}
	v.prune(rc.ID, p, ver.ID)
	return ver.ID, nil
}

func leftPad(n int64) string {
	const w = 19
	b := make([]byte, w)
	for i := w - 1; i >= 0; i-- {
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b)
}

func readVersion(meta string) (Version, error) {
	var x Version
	b, err := os.ReadFile(meta)
	if err == nil {
		err = json.Unmarshal(b, &x)
	}
	return x, err
}

// list returns the saved versions of one file, newest first.
func (v *versions) list(root, p string) ([]Version, error) {
	ms, err := filepath.Glob(filepath.Join(v.fileDir(root, p), "*.json"))
	out := []Version{}
	for _, m := range ms {
		if x, err := readVersion(m); err == nil {
			out = append(out, x)
		}
	}
	slices.SortFunc(out, func(a, b Version) int { return cmp.Compare(b.ID, a.ID) })
	return out, err
}

func (v *versions) drop(x Version) {
	base := filepath.Join(v.fileDir(x.Root, x.Path), x.ID)
	_ = os.Remove(base + ".json")
	_ = os.Remove(base + ".gz")
	_ = os.Remove(filepath.Dir(base)) // succeeds only when empty
}

func (v *versions) all() []Version {
	ms, _ := filepath.Glob(filepath.Join(v.dir, "*", "*", "*.json"))
	out := []Version{}
	for _, m := range ms {
		if x, err := readVersion(m); err == nil {
			out = append(out, x)
		}
	}
	slices.SortFunc(out, func(a, b Version) int { return cmp.Compare(b.ID, a.ID) })
	return out
}

// prune enforces the per-file count and the total size, but never drops keep.
func (v *versions) prune(root, p, keep string) {
	if l, _ := v.list(root, p); len(l) > v.perFile {
		for _, x := range l[v.perFile:] {
			v.drop(x)
		}
	}
	var total int64
	for _, x := range v.all() {
		if total += x.Stored; total > v.maxTotal && x.ID != keep {
			v.drop(x)
			total -= x.Stored
		}
	}
}

func (m *Manager) History(id, p string) ([]Version, error) {
	if _, ok := m.cfg.Root(id); !ok {
		return nil, httpx.NotFound("Dieses Verzeichnis ist nicht freigegeben.")
	}
	p, err := Clean(p)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.versions.list(id, p)
}

// Recent lists the latest changes across all files, including deleted ones.
func (m *Manager) Recent(id string) []Version {
	m.mu.Lock()
	defer m.mu.Unlock()
	l := slices.DeleteFunc(m.versions.all(), func(x Version) bool { return x.Root != id })
	return l[:min(len(l), 100)]
}

// OpenVersion returns the verified content reader of a saved version.
func (m *Manager) OpenVersion(id, p, ver string) (io.ReadCloser, Version, error) {
	nf := httpx.NotFound("Diese Version gibt es nicht mehr.")
	if _, ok := m.cfg.Root(id); !ok || !versionRe.MatchString(ver) {
		return nil, Version{}, nf
	}
	p, err := Clean(p)
	if err != nil {
		return nil, Version{}, err
	}
	base := filepath.Join(m.versions.fileDir(id, p), ver)
	x, err := readVersion(base + ".json")
	if err != nil {
		return nil, x, nf
	}
	f, err := os.Open(base + ".gz")
	if err != nil {
		return nil, x, nf
	}
	damaged := httpx.Errf(500, "damaged", "Die gespeicherte Version ist beschädigt.")
	z, err := gzip.NewReader(f)
	if err == nil {
		var s string
		if s, err = sum(z); err == nil && s != x.SHA256 {
			err = damaged
		}
	}
	if err != nil {
		f.Close()
		return nil, x, damaged
	}
	if _, err = f.Seek(0, io.SeekStart); err == nil {
		err = z.Reset(f)
	}
	if err != nil {
		f.Close()
		return nil, x, err
	}
	return struct {
		io.Reader
		io.Closer
	}{z, f}, x, nil
}

// Restore puts a saved version back; the present content becomes a version too.
func (m *Manager) Restore(id, p, ver, user string) (*Written, error) {
	rd, x, err := m.OpenVersion(id, p, ver)
	if err != nil {
		return nil, err
	}
	defer rd.Close()
	return m.Write(id, x.Path, rd, WriteOpt{Size: x.Size, Overwrite: true, User: user, Reason: "restore"})
}
