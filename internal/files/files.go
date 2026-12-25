// Package files gives access to explicitly configured directories and nothing
// else. All operations go through os.Root, which resolves every path component
// relative to an open directory handle, so neither "..", absolute paths nor
// symbolic links can leave the configured directory, even when the tree
// changes at the same time. Symbolic links are listed but never followed.
package files

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/DennoDhn/ServerDeck/internal/config"
	"github.com/DennoDhn/ServerDeck/internal/fsutil"
	"github.com/DennoDhn/ServerDeck/internal/httpx"
)

type Entry struct {
	Name  string    `json:"name"`
	Path  string    `json:"path"`
	Kind  string    `json:"kind"` // file, dir, link, other
	Size  int64     `json:"size"`
	Mtime time.Time `json:"mtime"`
	Mode  string    `json:"mode"`
}

type Manager struct {
	cfg      *config.Config
	mu       sync.Mutex // serialises changes, so history and content stay in step
	versions *versions
}

func New(cfg *config.Config, versionsDir string) (*Manager, error) {
	if err := os.MkdirAll(versionsDir, 0o700); err != nil {
		return nil, err
	}
	return &Manager{cfg: cfg, versions: &versions{dir: versionsDir,
		maxTotal: cfg.Limits.VersionsMB << 20, perFile: cfg.Limits.VersionsPerFile}}, nil
}

const maxList = 5000

var (
	errPath     = httpx.BadRequest("Der Pfad ist ungültig.")
	errLink     = httpx.Errf(403, "symlink", "Symbolische Links werden aus Sicherheitsgründen nicht geöffnet.")
	errReadOnly = httpx.Errf(403, "read_only", "Dieses Verzeichnis ist nur zum Lesen freigegeben.")
	errSpecial  = httpx.BadRequest("Das ist keine normale Datei.")
	errExists   = httpx.Conflict("exists", "Unter diesem Namen gibt es bereits eine Datei.")
	errChanged  = httpx.Conflict("changed", "Die Datei wurde zwischenzeitlich geändert. Lade sie neu und übertrage deine Änderung.")
)

// Clean validates a client-supplied relative path. "" and "." mean the root.
func Clean(p string) (string, error) {
	if p == "" || p == "." {
		return ".", nil
	}
	if !fs.ValidPath(p) || len(p) > 1024 || !utf8.ValidString(p) {
		return "", errPath
	}
	for _, seg := range strings.Split(p, "/") {
		if len(seg) > 255 || strings.ContainsFunc(seg, unicode.IsControl) {
			return "", errPath
		}
	}
	return p, nil
}

func translate(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, fs.ErrNotExist):
		return httpx.NotFound("Datei oder Verzeichnis nicht gefunden.")
	case errors.Is(err, fs.ErrPermission):
		return httpx.Errf(403, "permission", "Der Dienstbenutzer hat dafür keine Dateirechte. Hinweise stehen in der Installationsanleitung.")
	case errors.Is(err, syscall.ENOTEMPTY):
		return httpx.Conflict("not_empty", "Das Verzeichnis ist nicht leer.")
	case errors.Is(err, fs.ErrExist): // also matches ENOTEMPTY, hence the order
		return errExists
	case errors.Is(err, syscall.ENOSPC), errors.Is(err, syscall.EDQUOT):
		return httpx.Errf(507, "no_space", "Der Speicherplatz reicht nicht aus.")
	case errors.Is(err, syscall.ENOTDIR), errors.Is(err, syscall.EISDIR):
		return errPath
	}
	return err
}

// open returns the root handle and validates p, refusing symlinks on the way.
func (m *Manager) open(id, p string, write bool) (*os.Root, config.Root, string, error) {
	rc, ok := m.cfg.Root(id)
	if !ok {
		return nil, rc, "", httpx.NotFound("Dieses Verzeichnis ist nicht freigegeben.")
	}
	if write && !rc.Writable {
		return nil, rc, "", errReadOnly
	}
	p, err := Clean(p)
	if err != nil {
		return nil, rc, "", err
	}
	r, err := os.OpenRoot(rc.Path)
	if err != nil {
		return nil, rc, "", translate(err)
	}
	for i := range len(p) + 1 {
		if i < len(p) && p[i] != '/' {
			continue
		}
		st, err := r.Lstat(p[:i])
		if errors.Is(err, fs.ErrNotExist) {
			break // creating something new is decided by the caller
		}
		if err == nil && st.Mode()&fs.ModeSymlink != 0 {
			err = errLink
		}
		if err != nil {
			r.Close()
			return nil, rc, "", translate(err)
		}
	}
	return r, rc, p, nil
}

func kind(m fs.FileMode) string {
	switch {
	case m.IsRegular():
		return "file"
	case m.IsDir():
		return "dir"
	case m&fs.ModeSymlink != 0:
		return "link"
	}
	return "other"
}

func entry(p string, st fs.FileInfo) Entry {
	return Entry{Name: path.Base(p), Path: p, Kind: kind(st.Mode()), Size: st.Size(), Mtime: st.ModTime().UTC(), Mode: st.Mode().Perm().String()}
}

type Listing struct {
	Path      string       `json:"path"`
	Entries   []Entry      `json:"entries"`
	Truncated bool         `json:"truncated"`
	Space     fsutil.Space `json:"space"`
	Writable  bool         `json:"writable"`
}

func (m *Manager) List(id, p string) (*Listing, error) {
	r, rc, p, err := m.open(id, p, false)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	d, err := r.Open(p)
	if err != nil {
		return nil, translate(err)
	}
	defer d.Close()
	names, err := d.ReadDir(maxList + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, translate(err)
	}
	l := &Listing{Path: p, Entries: []Entry{}, Writable: rc.Writable}
	if len(names) > maxList {
		names, l.Truncated = names[:maxList], true
	}
	for _, n := range names {
		if st, err := n.Info(); err == nil {
			l.Entries = append(l.Entries, entry(path.Join(p, n.Name()), st))
		}
	}
	slices.SortFunc(l.Entries, func(a, b Entry) int {
		if (a.Kind == "dir") != (b.Kind == "dir") {
			if a.Kind == "dir" {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	l.Space, _ = fsutil.DiskSpace(rc.Path)
	return l, nil
}

type SearchResult struct {
	Entries   []Entry `json:"entries"`
	Truncated bool    `json:"truncated"`
}

func (m *Manager) Search(ctx context.Context, id, p, q string) (*SearchResult, error) {
	r, _, p, err := m.open(id, p, false)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	q = strings.ToLower(q)
	res := &SearchResult{Entries: []Entry{}}
	seen := 0
	err = fs.WalkDir(r.FS(), p, func(f string, d fs.DirEntry, err error) error {
		seen++
		if ctx.Err() != nil || seen > 50000 || len(res.Entries) >= 200 {
			res.Truncated = true
			return fs.SkipAll
		}
		if err != nil {
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if f != p && strings.Contains(strings.ToLower(d.Name()), q) {
			if st, err := d.Info(); err == nil {
				res.Entries = append(res.Entries, entry(f, st))
			}
		}
		return nil
	})
	return res, translate(err)
}

// openFile opens a regular file. O_NONBLOCK keeps a FIFO from blocking us
// between the check and the open.
func openFile(r *os.Root, p string) (*os.File, fs.FileInfo, error) {
	f, err := r.OpenFile(p, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, translate(err)
	}
	st, err := f.Stat()
	if err == nil && !st.Mode().IsRegular() {
		err = errSpecial
	}
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, st, nil
}

func (m *Manager) Open(id, p string) (*os.File, fs.FileInfo, error) {
	r, _, p, err := m.open(id, p, false)
	if err != nil {
		return nil, nil, err
	}
	defer r.Close()
	return openFile(r, p)
}

type Text struct {
	Entry
	Content  string `json:"content"`
	SHA256   string `json:"sha256"`
	Writable bool   `json:"writable"`
	CRLF     bool   `json:"crlf"`
}

func (m *Manager) ReadText(id, p string) (*Text, error) {
	f, st, err := m.Open(id, p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	limit := m.cfg.Limits.EditKB << 10
	if st.Size() > limit {
		return nil, httpx.Errf(413, "too_large", "Die Datei ist für die Textansicht zu groß. Du kannst sie herunterladen.")
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, translate(err)
	}
	if !utf8.Valid(b) || slices.Contains(b, 0) || int64(len(b)) > limit {
		return nil, httpx.Errf(415, "binary", "Die Datei ist keine UTF-8-Textdatei. Du kannst sie herunterladen.")
	}
	rc, _ := m.cfg.Root(id)
	h := sha256.Sum256(b)
	return &Text{Entry: entry(p, st), Content: string(b), SHA256: hex.EncodeToString(h[:]), Writable: rc.Writable,
		CRLF: strings.Contains(string(b), "\r\n")}, nil
}

func (m *Manager) Checksum(ctx context.Context, id, p string) (string, error) {
	f, _, err := m.Open(id, p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return sum(&ctxReader{ctx, f})
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

func sum(r io.Reader) (string, error) {
	h := sha256.New()
	_, err := io.Copy(h, r)
	return hex.EncodeToString(h.Sum(nil)), err
}

// CheckSpace verifies that size more bytes still leave the configured reserve.
func (m *Manager) CheckSpace(dir string, size int64) error {
	sp, err := fsutil.DiskSpace(dir)
	if err != nil {
		return err
	}
	if sp.Free-size < m.cfg.Limits.MinFreeMB<<20 {
		return httpx.Errf(507, "no_space", "Der freie Speicherplatz würde unter die eingestellte Reserve fallen.")
	}
	return nil
}

type WriteOpt struct {
	Size      int64  // announced size, for the space check; -1 if unknown
	Overwrite bool   // replace an existing file
	IfSHA256  string // existing content must match
	User      string
	Reason    string
}

type Written struct {
	Entry
	SHA256  string `json:"sha256"`
	Version string `json:"version,omitempty"` // id of the saved previous content
}

// Write stores src as p. The new content is complete and synced before it
// becomes visible, and an existing file is saved to the history first.
func (m *Manager) Write(id, p string, src io.Reader, o WriteOpt) (*Written, error) {
	r, rc, p, err := m.open(id, p, true)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	if p == "." {
		return nil, errPath
	}
	if err := m.CheckSpace(rc.Path, max(o.Size, 0)); err != nil {
		return nil, err
	}
	check := func() (fs.FileInfo, error) {
		st, err := r.Lstat(p)
		if errors.Is(err, fs.ErrNotExist) {
			if o.IfSHA256 != "" {
				return nil, errChanged
			}
			return nil, nil
		}
		if err != nil {
			return nil, translate(err)
		}
		if !st.Mode().IsRegular() {
			return nil, errSpecial
		}
		if !o.Overwrite {
			return nil, errExists
		}
		return st, nil
	}
	if _, err := check(); err != nil { // fail early, before receiving the data
		return nil, err
	}
	tmp := path.Join(path.Dir(p), ".serverdeck-"+fsutil.RandHex(8)+".part")
	f, err := r.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
	if err != nil {
		return nil, translate(err)
	}
	defer func() { _ = r.Remove(tmp) }() // no-op after a successful rename
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), src)
	if err == nil && o.Size >= 0 && n != o.Size {
		err = httpx.BadRequest("Die Übertragung war unvollständig.")
	}
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		var tooBig interface{ Error() string }
		if errors.As(err, &tooBig) && strings.Contains(err.Error(), "request body too large") {
			return nil, httpx.Errf(413, "too_large", "Die Datei überschreitet die eingestellte Obergrenze.")
		}
		return nil, translate(err)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	old, err := check()
	if err != nil {
		return nil, err
	}
	w := &Written{SHA256: hex.EncodeToString(h.Sum(nil))}
	if old == nil {
		// Link fails if the name was taken meanwhile; a plain rename would overwrite.
		if err := r.Link(tmp, p); err != nil {
			if errors.Is(err, fs.ErrExist) {
				return nil, errExists
			}
			if err := r.Rename(tmp, p); err != nil { // file systems without hard links
				return nil, translate(err)
			}
		}
	} else {
		if w.Version, err = m.save(r, rc, p, o.User, o.Reason, o.IfSHA256); err != nil {
			return nil, err
		}
		_ = r.Chmod(tmp, old.Mode().Perm())
		if s, ok := old.Sys().(*syscall.Stat_t); ok {
			_ = r.Chown(tmp, -1, int(s.Gid)) // keeps group access where permitted
		}
		if err := r.Rename(tmp, p); err != nil {
			return nil, translate(err)
		}
	}
	st, err := r.Lstat(p)
	if err != nil {
		return nil, translate(err)
	}
	w.Entry = entry(p, st)
	return w, nil
}

func (m *Manager) Mkdir(id, p string) error {
	r, _, p, err := m.open(id, p, true)
	if err != nil {
		return err
	}
	defer r.Close()
	return translate(r.Mkdir(p, 0o750))
}

func (m *Manager) Rename(id, from, to string) error {
	r, _, from, err := m.open(id, from, true)
	if err != nil {
		return err
	}
	defer r.Close()
	r2, _, to, err := m.open(id, to, true)
	if err != nil {
		return err
	}
	r2.Close()
	if from == "." || to == "." || strings.HasPrefix(to+"/", from+"/") {
		return errPath
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := r.Lstat(from); err != nil {
		return translate(err)
	}
	if _, err := r.Lstat(to); err == nil {
		return errExists
	}
	return translate(r.Rename(from, to))
}

// Delete removes a file (kept in the history) or an empty directory.
func (m *Manager) Delete(id, p, user string) (version string, err error) {
	r, rc, p, err := m.open(id, p, true)
	if err != nil {
		return "", err
	}
	defer r.Close()
	if p == "." {
		return "", errPath
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := r.Lstat(p)
	if err != nil {
		return "", translate(err)
	}
	if st.Mode().IsRegular() {
		if version, err = m.save(r, rc, p, user, "delete", ""); err != nil {
			return "", err
		}
	} else if !st.IsDir() {
		return "", errSpecial
	}
	return version, translate(r.Remove(p))
}
