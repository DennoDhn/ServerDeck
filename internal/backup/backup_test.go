package backup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/DennoDhn/ServerDeck/internal/config"
	"github.com/DennoDhn/ServerDeck/internal/files"
)

func put(t *testing.T, p, s string) {
	t.Helper()
	if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o755), os.WriteFile(p, []byte(s), 0o644)); err != nil {
		t.Fatal(err)
	}
}

func setup(t *testing.T) (*Manager, string) {
	t.Helper()
	d := t.TempDir()
	root := filepath.Join(d, "srv")
	put(t, filepath.Join(root, "conf", "a.txt"), "eins")
	put(t, filepath.Join(root, "conf", "deep", "b.txt"), "zwei")
	put(t, filepath.Join(root, "other.txt"), "nicht im Satz")
	put(t, filepath.Join(d, "state", "users.json"), "[]")
	if err := os.Symlink("/etc/passwd", filepath.Join(root, "conf", "link")); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Roots: []config.Root{{ID: "p", Name: "P", Path: root, Writable: true}},
		Limits: config.Limits{VersionsMB: 1, VersionsPerFile: 5},
		Backup: config.Backup{Keep: 2, MaxTotalMB: 10, Sets: []config.BackupSet{{ID: "conf", Name: "C", Root: "p", Paths: []string{"conf"}}}}}
	fm, err := files.New(cfg, filepath.Join(d, "versions"))
	if err != nil {
		t.Fatal(err)
	}
	m := &Manager{Cfg: cfg, Dir: filepath.Join(d, "backups"), State: filepath.Join(d, "state"), Files: fm}
	if err := os.Mkdir(m.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return m, root
}

func TestRoundTrip(t *testing.T) {
	m, root := setup(t)
	ctx := context.Background()
	i, err := m.Create(ctx, "conf", "manual", false)
	if err != nil {
		t.Fatal(err)
	}
	if i.Files != 2 || len(i.Skipped) != 1 || i.Verified.IsZero() {
		t.Fatalf("%+v", i)
	}
	if _, err := m.Create(ctx, "conf", "schedule", true); !errors.Is(err, ErrUnchanged) {
		t.Fatal("unchanged files were written again:", err)
	}
	put(t, filepath.Join(root, "conf", "a.txt"), "geändert")
	if err := os.RemoveAll(filepath.Join(root, "conf", "deep")); err != nil {
		t.Fatal(err)
	}
	p, err := m.Preview(ctx, i.ID)
	if err != nil || len(p) != 2 || p[0].State != "differs" || p[1].State != "missing" {
		t.Fatal(err, p)
	}
	r, err := m.Restore(ctx, i.ID, []string{"conf/a.txt", "conf/deep/b.txt", "../../etc/x"}, "u")
	if err != nil || len(r) != 3 || r[2].State != "failed" {
		t.Fatal(err, r)
	}
	for f, want := range map[string]string{"conf/a.txt": "eins", "conf/deep/b.txt": "zwei"} {
		if b, _ := os.ReadFile(filepath.Join(root, f)); string(b) != want {
			t.Errorf("%s: %q", f, b)
		}
	}
	if h, _ := m.Files.History("p", "conf/a.txt"); len(h) != 1 {
		t.Error("the replaced file is not in the history")
	}
}

func TestDamage(t *testing.T) {
	m, _ := setup(t)
	i, err := m.Create(context.Background(), "conf", "manual", false)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(m.archive(i.ID))
	b[len(b)/2] ^= 1
	if err := os.WriteFile(m.archive(i.ID), b, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Verify(context.Background(), i.ID); err == nil {
		t.Fatal("damage not detected")
	}
	if _, err := m.Restore(context.Background(), i.ID, []string{"conf/a.txt"}, "u"); err == nil {
		t.Fatal("damaged archive restored")
	}
	if _, err := m.Get("../../x"); err == nil {
		t.Fatal("traversal")
	}
}

func TestRetention(t *testing.T) {
	m, root := setup(t)
	var last string
	for n := range 4 {
		put(t, filepath.Join(root, "conf", "a.txt"), string(rune('a'+n)))
		i, err := m.Create(context.Background(), "conf", "manual", false)
		if err != nil {
			t.Fatal(err)
		}
		last = i.ID
	}
	l, _ := m.List()
	fs, _ := os.ReadDir(m.Dir)
	if len(l) != 2 || len(fs) != 4 {
		t.Fatal(len(l), len(fs))
	}
	if _, err := m.Get(last); err != nil {
		t.Fatal("newest archive removed")
	}
	m.Cfg.Limits.MinFreeMB = 1 << 30
	if _, err := m.Create(context.Background(), "conf", "manual", false); err == nil {
		t.Fatal("reserve ignored")
	}
}

func TestState(t *testing.T) {
	m, _ := setup(t)
	i, err := m.Create(context.Background(), StateSet, "manual", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Restore(context.Background(), i.ID, []string{"x"}, "u"); err == nil {
		t.Fatal("state restored through the web")
	}
	dest := filepath.Join(t.TempDir(), "out")
	if err := ExtractState(m.archive(i.ID), dest); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dest, "state", "users.json")); string(b) != "[]" {
		t.Fatalf("%q", b)
	}
	if ExtractState(m.archive(i.ID), dest) == nil {
		t.Fatal("existing target overwritten")
	}
}

func TestNext(t *testing.T) {
	n := time.Date(2026, 12, 31, 23, 0, 0, 0, time.UTC)
	if x := Next(n, "04:20"); x != time.Date(2027, 1, 1, 4, 20, 0, 0, time.UTC) {
		t.Fatal(x)
	}
	if x := Next(n, "23:30"); x.Day() != 31 {
		t.Fatal(x)
	}
	if x := Next(n, "23:00"); !x.After(n) {
		t.Fatal(x)
	}
}
