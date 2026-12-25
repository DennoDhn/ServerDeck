// Package helper is the only part of ServerDeck that runs as root. It listens
// on a Unix socket, accepts a handful of typed requests from the service user
// and checks every one of them against the root-owned configuration itself.
// It never runs a shell and never accepts a path or command from the client.
package helper

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/DennoDhn/ServerDeck/internal/config"
	"github.com/DennoDhn/ServerDeck/internal/services"
)

type Request struct {
	Op     string `json:"op"` // ping, status, action, log, base-updates
	Name   string `json:"name,omitempty"`
	Action string `json:"action,omitempty"`
	User   string `json:"user,omitempty"` // for the audit trail only
}

type Response struct {
	OK     bool   `json:"ok"`
	Error  string `json:"error,omitempty"`
	State  string `json:"state,omitempty"`
	Output string `json:"output,omitempty"`
}

var ErrUnavailable = errors.New("helper not available")

const (
	maxReq  = 4 << 10
	maxResp = 2 << 20
	LogTail = 256 << 10
)

// Call sends one request. Every connection carries exactly one exchange.
func Call(ctx context.Context, socket string, r Request) (Response, error) {
	if socket == "" {
		return Response{}, ErrUnavailable
	}
	var d net.Dialer
	c, err := d.DialContext(ctx, "unix", socket)
	if err != nil {
		return Response{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer c.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = c.SetDeadline(dl)
	} else {
		_ = c.SetDeadline(time.Now().Add(100 * time.Second))
	}
	if err := json.NewEncoder(c).Encode(r); err != nil {
		return Response{}, err
	}
	var resp Response
	if err := json.NewDecoder(io.LimitReader(c, maxResp)).Decode(&resp); err != nil {
		return Response{}, err
	}
	if !resp.OK {
		return resp, errors.New(resp.Error)
	}
	return resp, nil
}

type Server struct {
	Cfg    *config.Config
	UID    int // the only peer besides root that may talk to us
	Log    *slog.Logger
	action sync.Mutex
}

// CheckConfigOwner refuses a configuration that someone other than root could edit.
func CheckConfigOwner(path string) error {
	for _, p := range []string{path, filepath.Dir(path)} {
		st, err := os.Lstat(p)
		if err != nil {
			return err
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%s must not be a symbolic link", p)
		}
		if ownerUID(st) != 0 || st.Mode().Perm()&0o022 != 0 {
			return fmt.Errorf("%s must belong to root and must not be writable by others", p)
		}
	}
	return nil
}

func Listen(socket, runAs string) (net.Listener, int, error) {
	u, err := user.Lookup(runAs)
	if err != nil {
		return nil, 0, err
	}
	uid, _ := strconv.Atoi(u.Uid)
	gid, _ := strconv.Atoi(u.Gid)
	if uid == 0 {
		return nil, 0, errors.New("the service user must not be root")
	}
	dir := filepath.Dir(socket)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, 0, err
	}
	if err := errors.Join(os.Chown(dir, 0, gid), os.Chmod(dir, 0o750)); err != nil {
		return nil, 0, err
	}
	if err := os.Remove(socket); err != nil && !os.IsNotExist(err) {
		return nil, 0, err
	}
	l, err := net.Listen("unix", socket)
	if err != nil {
		return nil, 0, err
	}
	if err := errors.Join(os.Chown(socket, 0, gid), os.Chmod(socket, 0o660)); err != nil {
		l.Close()
		return nil, 0, err
	}
	return l, uid, nil
}

func (s *Server) Serve(ctx context.Context, l net.Listener) error {
	go func() { <-ctx.Done(); l.Close() }()
	slots := make(chan struct{}, 8)
	for {
		c, err := l.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		slots <- struct{}{}
		go func() {
			defer func() { <-slots }()
			defer c.Close()
			s.conn(ctx, c.(*net.UnixConn))
		}()
	}
}

func (s *Server) conn(ctx context.Context, c *net.UnixConn) {
	_ = c.SetDeadline(time.Now().Add(100 * time.Second))
	uid, err := peerUID(c)
	if err != nil || (uid != s.UID && uid != 0) {
		s.Log.Warn("rejected peer", "uid", uid, "err", err)
		return
	}
	line, err := bufio.NewReader(io.LimitReader(c, maxReq)).ReadBytes('\n')
	if err != nil {
		return
	}
	var r Request
	resp := Response{}
	if err := json.Unmarshal(line, &r); err != nil {
		resp.Error = "invalid request"
	} else {
		resp = s.Do(ctx, r)
	}
	_ = json.NewEncoder(c).Encode(resp)
}

func fail(msg string) Response { return Response{Error: msg} }

// Do validates and executes one request.
func (s *Server) Do(ctx context.Context, r Request) Response {
	switch r.Op {
	case "ping":
		return Response{OK: true}
	case "status":
		if !config.ValidServiceName(r.Name) {
			return fail("invalid service name")
		}
		if _, ok := s.Cfg.Service(r.Name); !ok {
			return fail("service is not configured")
		}
		st, out := services.Status(ctx, r.Name)
		return Response{OK: true, State: string(st), Output: out}
	case "action":
		svc, ok := s.Cfg.Service(r.Name)
		switch {
		case !ok:
			return fail("service is not configured")
		case config.IsCritical(r.Name):
			return fail("service is protected")
		case !slices.Contains(config.Actions, r.Action) || !slices.Contains(svc.Actions, r.Action):
			return fail("action is not permitted for this service")
		}
		s.action.Lock()
		defer s.action.Unlock()
		out, err := services.Act(ctx, r.Name, r.Action)
		s.Log.Info("service action", "service", r.Name, "action", r.Action, "user", strconv.Quote(r.User), "ok", err == nil)
		st, _ := services.Status(ctx, r.Name)
		if err != nil {
			return Response{Error: "action failed: " + err.Error(), Output: out, State: string(st)}
		}
		return Response{OK: true, Output: out, State: string(st)}
	case "log":
		l, ok := s.Cfg.Log(r.Name)
		if !ok {
			return fail("log is not configured")
		}
		// Directories the service user can write to are off limits: it could swap
		// a parent directory for a symbolic link and read any file through root.
		if !strings.HasPrefix(l.Path, "/var/log/") || strings.HasPrefix(l.Path, s.Cfg.LogDir+"/") {
			return fail("log is outside of the system log directory")
		}
		b, err := Tail(l.Path, LogTail)
		if err != nil {
			return fail("log is not readable")
		}
		return Response{OK: true, Output: strings.ToValidUTF8(string(b), "\uFFFD")}
	case "base-updates":
		// Only looks at updates that were already fetched; no network access.
		cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(cctx, "/usr/sbin/freebsd-update", "updatesready")
		cmd.Env = []string{"PATH=/sbin:/bin:/usr/sbin:/usr/bin", "HOME=/root", "LC_ALL=C", "PAGER=cat"}
		out, err := cmd.Output()
		var ee *exec.ExitError
		switch {
		case err == nil:
			return Response{OK: true, State: "ready", Output: string(out)}
		case errors.As(err, &ee) && ee.ExitCode() == 2:
			return Response{OK: true, State: "none", Output: string(out)}
		}
		return fail("freebsd-update updatesready failed")
	}
	return fail("unknown operation")
}

// Tail returns the last n bytes of a regular file, starting at a full line.
// The final path component must not be a symbolic link.
func Tail(path string, n int64) ([]byte, error) {
	f, err := openLog(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	cut := st.Size() > n
	if cut {
		if _, err := f.Seek(-n, io.SeekEnd); err != nil {
			return nil, err
		}
	}
	b, err := io.ReadAll(io.LimitReader(f, n))
	if i := slices.Index(b, '\n'); cut && i >= 0 {
		b = b[i+1:]
	}
	return b, err
}
