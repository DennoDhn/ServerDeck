package files

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"testing/iotest"

	"github.com/DennoDhn/ServerDeck/internal/config"
	"github.com/DennoDhn/ServerDeck/internal/httpx"
)

func setup(t *testing.T) (*Manager, string) {
	t.Helper()
	d := t.TempDir()
	root := filepath.Join(d, "root")
	for _, p := range []string{root, filepath.Join(root, "sub")} {
		if err := os.Mkdir(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	put(t, filepath.Join(d, "secret"), "geheim")
	put(t, filepath.Join(root, "a.conf"), "eins\n")
	cfg := &config.Config{Roots: []config.Root{{ID: "p", Name: "P", Path: root, Writable: true}, {ID: "ro", Name: "RO", Path: root}},
		Limits: config.Limits{EditKB: 64, VersionsMB: 1, VersionsPerFile: 3}}
	m, err := New(cfg, filepath.Join(d, "versions"))
	if err != nil {
		t.Fatal(err)
	}
	return m, root
}

func put(t *testing.T, p, s string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func code(err error) string {
	var e *httpx.Error
	if errors.As(err, &e) {
		return e.Code
	}
	if err != nil {
		return "raw:" + err.Error()
	}
	return ""
}

func TestEscapes(t *testing.T) {
	m, root := setup(t)
	for link, target := range map[string]string{"abs": "/etc", "up": "../secret", "dirup": "..", "inside": "a.conf"} {
		if err := os.Symlink(target, filepath.Join(root, link)); err != nil {
			t.Fatal(err)
		}
	}
	paths := []string{"../secret", "/etc/passwd", "sub/../../secret", "abs/passwd", "up", "dirup/secret", "inside",
		"a\x00b", "sub//x", "./a.conf", "sub/", "..", strings.Repeat("a", 300)}
	for _, p := range paths {
		if f, _, err := m.Open("p", p); err == nil {
			f.Close()
			t.Errorf("opened %q", p)
		}
		if _, err := m.Write("p", p, strings.NewReader("x"), WriteOpt{Size: 1, Overwrite: true}); err == nil {
			t.Errorf("wrote %q", p)
		}
		if _, err := m.Delete("p", p, "u"); err == nil {
			t.Errorf("deleted %q", p)
		}
		if m.Rename("p", "a.conf", p) == nil {
			t.Errorf("renamed to %q", p)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(filepath.Dir(root), "secret")); string(b) != "geheim" {
		t.Fatal("file outside was changed")
	}
	l, err := m.List("p", "")
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]string{}
	for _, e := range l.Entries {
		kinds[e.Name] = e.Kind
	}
	if kinds["abs"] != "link" || kinds["sub"] != "dir" || kinds["a.conf"] != "file" {
		t.Fatal(kinds)
	}
	res, err := m.Search(context.Background(), "p", "", "passwd")
	if err != nil || len(res.Entries) != 0 {
		t.Fatal("search followed a link", err, res)
	}
	if _, err := m.List("nope", ""); code(err) != "not_found" {
		t.Fatal(err)
	}
}

func TestFIFODoesNotBlock(t *testing.T) {
	m, root := setup(t)
	if err := syscall.Mkfifo(filepath.Join(root, "pipe"), 0o644); err != nil {
		t.Skip(err)
	}
	if _, err := m.ReadText("p", "pipe"); code(err) != "bad_request" {
		t.Fatal(err)
	}
}

func TestReadOnly(t *testing.T) {
	m, _ := setup(t)
	_, w := m.Write("ro", "x", strings.NewReader(""), WriteOpt{})
	_, d := m.Delete("ro", "a.conf", "u")
	for _, err := range []error{w, d, m.Mkdir("ro", "x"), m.Rename("ro", "a.conf", "b")} {
		if code(err) != "read_only" {
			t.Error(err)
		}
	}
}

func TestEditHistoryRestore(t *testing.T) {
	m, root := setup(t)
	tx, err := m.ReadText("p", "a.conf")
	if err != nil || tx.Content != "eins\n" {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(root, "a.conf"), 0o600); err != nil {
		t.Fatal(err)
	}
	w, err := m.Write("p", "a.conf", strings.NewReader("zwei\n"), WriteOpt{Size: 5, Overwrite: true, IfSHA256: tx.SHA256, User: "u", Reason: "edit"})
	if err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(filepath.Join(root, "a.conf")); st.Mode().Perm() != 0o600 {
		t.Error("permissions were not kept")
	}
	if _, err := m.Write("p", "a.conf", strings.NewReader("alt"), WriteOpt{Size: 3, Overwrite: true, IfSHA256: tx.SHA256}); code(err) != "changed" {
		t.Error("lost update:", err)
	}
	h, _ := m.History("p", "a.conf")
	if len(h) != 1 || h[0].ID != w.Version || h[0].User != "u" {
		t.Fatal(h)
	}
	if _, err := m.Restore("p", "a.conf", h[0].ID, "u"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "a.conf")); string(b) != "eins\n" {
		t.Fatalf("%q", b)
	}
	// Deleting keeps the content.
	ver, err := m.Delete("p", "a.conf", "u")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Restore("p", "a.conf", ver, "u"); err != nil {
		t.Fatal(err)
	}
	for i := range 6 {
		if _, err := m.Write("p", "a.conf", strings.NewReader(strings.Repeat("x", i+1)), WriteOpt{Size: -1, Overwrite: true}); err != nil {
			t.Fatal(err)
		}
	}
	if h, _ = m.History("p", "a.conf"); len(h) != 3 {
		t.Fatal("per-file limit ignored", len(h))
	}
	// A damaged version must not be restored.
	blob := filepath.Join(m.versions.fileDir("p", "a.conf"), h[0].ID+".gz")
	b, _ := os.ReadFile(blob)
	b[len(b)/2] ^= 0xff
	if err := os.WriteFile(blob, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Restore("p", "a.conf", h[0].ID, "u"); code(err) != "damaged" {
		t.Error(err)
	}
	if _, _, err := m.OpenVersion("p", "a.conf", "../../../secret"); code(err) != "not_found" {
		t.Error(err)
	}
}

func TestVersionsTotalLimit(t *testing.T) {
	m, _ := setup(t)
	m.versions.maxTotal = 2000
	for _, n := range []string{"b", "c", "d", "e", "f"} {
		for range 2 {
			r := io.LimitReader(rnd{}, 700)
			if _, err := m.Write("p", n, r, WriteOpt{Size: 700, Overwrite: true}); err != nil {
				t.Fatal(err)
			}
		}
	}
	var sum int64
	for _, v := range m.versions.all() {
		sum += v.Stored
	}
	if sum == 0 || sum > 2000 {
		t.Fatal("history size", sum)
	}
}

type rnd struct{}

var ctr uint32 = 1

func (rnd) Read(p []byte) (int, error) {
	for i := range p {
		ctr = ctr*1664525 + 1013904223
		p[i] = byte(ctr >> 24)
	}
	return len(p), nil
}

func TestUpload(t *testing.T) {
	m, root := setup(t)
	if _, err := m.Write("p", "a.conf", strings.NewReader("x"), WriteOpt{Size: 1}); code(err) != "exists" {
		t.Error("silent overwrite:", err)
	}
	if _, err := m.Write("p", "neu", strings.NewReader("ab"), WriteOpt{Size: 3}); code(err) != "bad_request" {
		t.Error("truncated upload accepted:", err)
	}
	if _, err := m.Write("p", "neu", io.MultiReader(strings.NewReader("ab"), iotest.ErrReader(io.ErrUnexpectedEOF)), WriteOpt{Size: -1}); err == nil {
		t.Error("broken upload accepted")
	}
	l, _ := m.List("p", "")
	if len(l.Entries) != 2 {
		t.Error("leftovers:", l.Entries)
	}
	m.cfg.Limits.MinFreeMB = 1 << 30
	if _, err := m.Write("p", "neu", strings.NewReader("ab"), WriteOpt{Size: 2}); code(err) != "no_space" {
		t.Error(err)
	}
	m.cfg.Limits.MinFreeMB = 0
	put(t, filepath.Join(root, "bin"), "a\x00b")
	if _, err := m.ReadText("p", "bin"); code(err) != "binary" {
		t.Error(err)
	}
	put(t, filepath.Join(root, "sub", "f"), "")
	if _, err := m.Delete("p", "sub", "u"); code(err) != "not_empty" {
		t.Error(err)
	}
}

func FuzzClean(f *testing.F) {
	for _, s := range []string{"a/b", "../x", "/x", "a/../b", "a\x00", "."} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if p, err := Clean(s); err == nil && !filepath.IsLocal(p) {
			t.Fatalf("%q -> %q", s, p)
		}
	})
}
