// Package services wraps FreeBSD's service(8). It is used by both the web
// process (read-only) and the privileged helper.
package services

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/DennoDhn/ServerDeck/internal/config"
)

type State string

const (
	Running State = "running"
	Stopped State = "stopped"
	Unknown State = "unknown"
)

// Bin is a variable so that tests can point it at a stub.
var Bin = "/usr/sbin/service"

type output struct{ b []byte }

func (o *output) Write(p []byte) (int, error) {
	if room := 64<<10 - len(o.b); room > 0 {
		o.b = append(o.b, p[:min(room, len(p))]...)
	}
	return len(p), nil // excess is dropped, not an error: the service must not see EPIPE
}

func call(ctx context.Context, d time.Duration, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	cmd := exec.CommandContext(ctx, Bin, args...)
	cmd.Env = []string{"PATH=/sbin:/bin:/usr/sbin:/usr/bin:/usr/local/sbin:/usr/local/bin", "HOME=/", "LC_ALL=C"}
	// Daemons inherit stdout; do not wait for them to close it.
	cmd.WaitDelay = 2 * time.Second
	o := &output{}
	cmd.Stdout, cmd.Stderr = o, o
	err := cmd.Run()
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil
	}
	return strings.TrimSpace(string(o.b)), err
}

func Status(ctx context.Context, name string) (State, string) {
	if !config.ValidServiceName(name) {
		return Unknown, "ungültiger Name"
	}
	out, err := call(ctx, 10*time.Second, name, "onestatus")
	l := strings.ToLower(out)
	switch {
	case strings.Contains(l, "not running"):
		return Stopped, out
	case strings.Contains(l, "is running"), strings.Contains(l, "running as pid"):
		return Running, out
	case strings.Contains(l, "unknown directive"), strings.Contains(l, "does not exist"):
		return Unknown, out
	case err == nil && l != "":
		return Unknown, out
	}
	return Unknown, out
}

// Act runs start, stop or restart. The "one" prefix makes it work for services
// that are not enabled in rc.conf, without changing rc.conf.
func Act(ctx context.Context, name, action string) (string, error) {
	return call(ctx, 90*time.Second, name, "one"+action)
}

var enabled struct {
	sync.Mutex
	key   string
	names []string
}

// Enabled lists the rc.d scripts that are switched on. "service -e" starts a
// process per script and writes a warning to syslog for every variable without
// a valid value, so the answer is kept until something it depends on changes.
func Enabled(ctx context.Context) ([]string, error) {
	enabled.Lock()
	defer enabled.Unlock()
	key := ""
	for _, p := range []string{Bin, "/etc/defaults/rc.conf", "/etc/rc.conf", "/etc/rc.conf.local", "/etc/rc.conf.d", "/usr/local/etc/rc.conf.d", "/usr/local/etc/rc.d"} {
		if st, err := os.Stat(p); err == nil {
			key += p + st.ModTime().String()
		}
	}
	if enabled.names != nil && enabled.key == key {
		return enabled.names, nil
	}
	out, err := call(ctx, 20*time.Second, "-e")
	if err != nil {
		return nil, err
	}
	names := []string{}
	for line := range strings.Lines(out) {
		if n := filepath.Base(strings.TrimSpace(line)); config.ValidServiceName(n) {
			names = append(names, n)
		}
	}
	enabled.key, enabled.names = key, names
	return names, nil
}
