// Package app wires the modules together and runs the web service.
package app

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/DennoDhn/ServerDeck/internal/auth"
	"github.com/DennoDhn/ServerDeck/internal/backup"
	"github.com/DennoDhn/ServerDeck/internal/config"
	"github.com/DennoDhn/ServerDeck/internal/diag"
	"github.com/DennoDhn/ServerDeck/internal/eventlog"
	"github.com/DennoDhn/ServerDeck/internal/files"
	"github.com/DennoDhn/ServerDeck/internal/httpx"
	"github.com/DennoDhn/ServerDeck/internal/sysinfo"
	"github.com/DennoDhn/ServerDeck/internal/tlsca"
	"github.com/DennoDhn/ServerDeck/internal/workflow"
)

// Version is set at build time.
var Version = "0.0.0-dev"

// Module is the contract for extensions. See docs/MODULES.md.
type Module interface {
	Routes(s *httpx.Server, prefix string)
}

// ModuleInfo is what the interface needs to show a module.
type ModuleInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type App struct {
	Cfg      *config.Config
	Log      *eventlog.Log
	Users    *auth.Store
	Sessions *auth.Sessions
	Throttle *auth.Throttle
	Info     *sysinfo.Collector
	Backup   *backup.Manager
	HTTP     *httpx.Server

	modules []ModuleInfo
	certs   *tlsca.Reloader
	svc     svcCache
}

func StateDir(c *config.Config) string { return filepath.Join(c.DataDir, "state") }

// New prepares all directories and registers every route.
func New(cfg *config.Config, web fs.FS) (*App, error) {
	state := StateDir(cfg)
	dirs := map[string]string{"workflows": filepath.Join(state, "workflows"),
		"versions": filepath.Join(cfg.DataDir, "versions"), "backups": filepath.Join(cfg.DataDir, "backups")}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
	}
	a := &App{Cfg: cfg, Info: sysinfo.New(), Throttle: auth.NewThrottle(),
		Sessions: auth.NewSessions(time.Duration(cfg.Session.IdleMinutes)*time.Minute, time.Duration(cfg.Session.MaxHours)*time.Hour)}
	var err error
	if a.Log, err = eventlog.Open(cfg.LogDir); err != nil {
		return nil, err
	}
	if a.Users, err = auth.OpenStore(state); err != nil {
		return nil, err
	}
	fm, err := files.New(cfg, dirs["versions"])
	if err != nil {
		return nil, err
	}
	a.Backup = &backup.Manager{Cfg: cfg, Dir: dirs["backups"], State: state, Files: fm}
	if cfg.TLS != nil {
		a.certs = &tlsca.Reloader{Cert: cfg.TLS.Cert, Key: cfg.TLS.Key}
		if _, err := a.certs.Get(nil); err != nil {
			return nil, fmt.Errorf("tls: %w", err)
		}
	}
	a.HTTP = httpx.New(cfg, a.Log, a.Users, a.Sessions)
	a.accountRoutes()
	if err := a.webRoutes(web); err != nil {
		return nil, err
	}

	a.add("system", "Übersicht", systemModule{a})
	a.add("services", "Dienste", servicesModule{a})
	a.add("files", "Dateien", fm)
	a.add("workflows", "Abläufe", &workflow.Module{Dir: dirs["workflows"]})
	a.add("diagnostics", "Diagnose", &diag.Module{Cfg: cfg, Log: a.Log, Info: a.Info, Version: Version, Services: a.reportServices})
	a.add("backup", "Sicherungen", a.Backup)
	return a, nil
}

// add registers a module unless the configuration switches it off.
func (a *App) add(id, name string, m Module) {
	if !a.Cfg.ModuleEnabled(id) {
		return
	}
	m.Routes(a.HTTP, "/api/"+id)
	a.modules = append(a.modules, ModuleInfo{id, name})
}

// Run serves until ctx ends.
func (a *App) Run(ctx context.Context) error {
	debug.SetMemoryLimit(a.Cfg.Limits.MemoryMB << 20)
	debug.SetGCPercent(50) // trade a little CPU for a smaller idle footprint
	srv := &http.Server{Handler: a.HTTP.Root(), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second,
		WriteTimeout: 2 * time.Minute, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 32 << 10,
		ErrorLog: log.New(&noise{a: a}, "", 0)}
	if a.certs != nil {
		srv.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: a.certs.Get}
	}
	errc := make(chan error, len(a.Cfg.Listen))
	for _, addr := range a.Cfg.Listen {
		l, err := listen(ctx, addr)
		if err != nil {
			return errors.Join(err, srv.Close())
		}
		l = &guard{Listener: l, cfg: a.Cfg}
		go func() {
			if a.certs != nil {
				errc <- srv.ServeTLS(l, "", "")
			} else {
				errc <- srv.Serve(l)
			}
		}()
	}
	var wg sync.WaitGroup
	if a.Cfg.ModuleEnabled("backup") {
		wg.Go(func() { a.Backup.Run(ctx, a.scheduled) })
	}
	a.Log.Add(eventlog.Event{Level: "info", Kind: "app", Action: "start", Msg: "ServerDeck " + Version, Data: map[string]any{"listen": a.Cfg.Listen}})
	var err error
	select {
	case err = <-errc:
	case <-ctx.Done():
	}
	sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if srv.Shutdown(sctx) != nil {
		_ = srv.Close()
	}
	if err == nil {
		wg.Wait()
	}
	a.Log.Add(eventlog.Event{Level: "info", Kind: "app", Action: "stop"})
	a.Log.Close()
	return err
}

// listen waits for the address to appear: at boot, DHCP may still be at work.
func listen(ctx context.Context, addr string) (net.Listener, error) {
	var lc net.ListenConfig
	for try := 0; ; try++ {
		l, err := lc.Listen(ctx, "tcp", addr)
		if err == nil || try == 30 || !strings.Contains(err.Error(), "assign requested address") {
			return l, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

// guard drops connections from outside the permitted networks before TLS.
type guard struct {
	net.Listener
	cfg *config.Config
}

func (g *guard) Accept() (net.Conn, error) {
	for {
		c, err := g.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if t, ok := c.RemoteAddr().(*net.TCPAddr); ok && g.cfg.AllowedAddr(t.AddrPort().Addr()) {
			return c, nil
		}
		c.Close()
	}
}

// noise forwards net/http's own messages, at most one per minute: failed TLS
// handshakes from port scanners must not fill the disk.
type noise struct {
	a    *App
	mu   sync.Mutex
	last time.Time
}

func (n *noise) Write(p []byte) (int, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if time.Since(n.last) > time.Minute {
		n.last = time.Now()
		n.a.Log.Add(eventlog.Event{Level: "warn", Kind: "app", Action: "http.server", Msg: strings.TrimSpace(string(p))})
	}
	return len(p), nil
}

func (a *App) scheduled(set string, i *backup.Info, err error) {
	e := eventlog.Event{Level: "info", Kind: "app", Action: "backup.schedule", Msg: set}
	switch {
	case errors.Is(err, backup.ErrUnchanged):
		e.Msg += ": unverändert, keine neue Sicherung"
	case err != nil:
		e.Level, e.Msg = "error", set+": "+err.Error()
	default:
		e.Data = map[string]any{"id": i.ID, "files": i.Files, "archive": i.Archive}
	}
	a.Log.Add(e)
}
