package helper

import (
	"context"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DennoDhn/ServerDeck/internal/config"
	"github.com/DennoDhn/ServerDeck/internal/services"
)

func stub(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	log := filepath.Join(d, "calls")
	f := filepath.Join(d, "service")
	if err := os.WriteFile(f, []byte("#!/bin/sh\necho \"$@\" >> "+log+"\ncase $2 in onestatus) echo \"$1 is running as pid 1.\";; esac\n"), 0o755); err != nil { //nolint:gosec
		t.Fatal(err)
	}
	old := services.Bin
	services.Bin = f
	t.Cleanup(func() { services.Bin = old })
	return log
}

func server() *Server {
	return &Server{UID: os.Getuid(), Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Cfg: &config.Config{LogDir: "/var/log/serverdeck",
		Services: []config.Service{{Name: "web", Actions: []string{"restart"}}, {Name: "sshd", Actions: []string{"stop"}}, {Name: "db"}},
		Logs:     []config.Log{{ID: "own", Path: "/var/log/serverdeck/x"}, {ID: "srv", Path: "/srv/x.log"}}}}
}

func TestPolicy(t *testing.T) {
	calls := stub(t)
	s := server()
	deny := []Request{{Op: "action", Name: "sshd", Action: "stop"}, {Op: "action", Name: "web", Action: "stop"}, {Op: "action", Name: "db", Action: "restart"},
		{Op: "action", Name: "other", Action: "restart"}, {Op: "action", Name: "web; id", Action: "restart"}, {Op: "action", Name: "web", Action: "restart; id"},
		{Op: "status", Name: "other"}, {Op: "status", Name: "../x"}, {Op: "exec", Name: "id"}, {}, {Op: "log", Name: "nope"},
		{Op: "log", Name: "own"}, {Op: "log", Name: "srv"}}
	for _, r := range deny {
		if s.Do(context.Background(), r).OK {
			t.Errorf("permitted: %+v", r)
		}
	}
	if b, _ := os.ReadFile(calls); len(b) != 0 {
		t.Fatalf("denied requests ran commands: %s", b)
	}
	if r := s.Do(context.Background(), Request{Op: "action", Name: "web", Action: "restart"}); !r.OK || r.State != "running" {
		t.Fatalf("%+v", r)
	}
	if b, _ := os.ReadFile(calls); string(b) != "web onerestart\nweb onestatus\n" {
		t.Fatalf("%q", b)
	}
}

func TestSocket(t *testing.T) {
	stub(t)
	sock := filepath.Join(t.TempDir(), "s")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := server()
	go func() { _ = s.Serve(ctx, l) }()
	if r, err := Call(ctx, sock, Request{Op: "ping"}); err != nil || !r.OK {
		t.Fatal(err, r)
	}
	if _, err := Call(ctx, sock, Request{Op: "action", Name: "sshd", Action: "stop"}); err == nil {
		t.Fatal("no error")
	}
	// Garbage and oversized input must not crash or hang the helper.
	for _, in := range []string{"garbage\n", strings.Repeat("a", 10000), "\n", "{\"op\":5}\n"} {
		c, err := net.Dial("unix", sock)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = c.Write([]byte(in))
		_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
		b, _ := io.ReadAll(c)
		if strings.Contains(string(b), `"ok":true`) {
			t.Error(string(b))
		}
		c.Close()
	}
	if _, err := Call(ctx, filepath.Join(t.TempDir(), "none"), Request{Op: "ping"}); err == nil {
		t.Fatal("missing helper not reported")
	}
}

func TestPeerRejected(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root is always permitted; the denied path needs an unprivileged run")
	}
	sock := filepath.Join(t.TempDir(), "s")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := server()
	s.UID = os.Getuid() + 1
	go func() { _ = s.Serve(ctx, l) }()
	if _, err := Call(ctx, sock, Request{Op: "ping"}); err == nil {
		t.Fatal("foreign user accepted")
	}
}

func TestTail(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "log")
	if err := os.WriteFile(p, []byte("eins\nzwei\ndrei\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if b, err := Tail(p, 8); err != nil || string(b) != "drei\n" {
		t.Fatalf("%q %v", b, err)
	}
	if b, _ := Tail(p, 100); string(b) != "eins\nzwei\ndrei\n" {
		t.Fatalf("%q", b)
	}
	if err := os.Symlink(p, filepath.Join(d, "link")); err != nil {
		t.Fatal(err)
	}
	for _, x := range []string{"link", ".", "none"} {
		if _, err := Tail(filepath.Join(d, x), 8); err == nil {
			t.Error("read", x)
		}
	}
}

func TestConfigOwner(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.json")
	if err := os.WriteFile(p, nil, 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, 0o666); err != nil {
		t.Fatal(err)
	}
	if CheckConfigOwner(p) == nil {
		t.Fatal("world-writable configuration accepted")
	}
}
