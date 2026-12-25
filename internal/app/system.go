package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/DennoDhn/ServerDeck/internal/auth"
	"github.com/DennoDhn/ServerDeck/internal/config"
	"github.com/DennoDhn/ServerDeck/internal/diag"
	"github.com/DennoDhn/ServerDeck/internal/helper"
	"github.com/DennoDhn/ServerDeck/internal/httpx"
	"github.com/DennoDhn/ServerDeck/internal/services"
	"github.com/DennoDhn/ServerDeck/internal/sysinfo"
	"github.com/DennoDhn/ServerDeck/internal/update"
)

type systemModule struct{ a *App }

func (m systemModule) Routes(s *httpx.Server, prefix string) {
	a, read := m.a, httpx.Opt{Role: auth.Viewer}
	s.Handle("GET "+prefix+"/live", read, func(*httpx.Ctx) (any, error) { return a.Info.Live(), nil })
	s.Handle("GET "+prefix+"/static", read, func(*httpx.Ctx) (any, error) { return a.Info.Static(), nil })
	s.Handle("GET "+prefix+"/updates", read, func(c *httpx.Ctx) (any, error) {
		c.Extend(time.Minute)
		o, err := sysinfo.OutdatedPackages(c.R.Context())
		if err != nil {
			return nil, err
		}
		res := map[string]any{"packages": o}
		// Without the helper the state of the base system is simply unknown.
		if r, err := helper.Call(c.R.Context(), a.Cfg.HelperSocket, helper.Request{Op: "base-updates"}); err == nil {
			res["base"] = r.State
		}
		return res, nil
	})
	s.Handle("POST "+prefix+"/check-release", httpx.Opt{Role: auth.Operator}, func(c *httpx.Ctx) (any, error) {
		r, err := update.Check(c.R.Context(), Version)
		if err != nil {
			return nil, httpx.Errf(502, "update_check", "GitHub ist nicht erreichbar oder hat unerwartet geantwortet.")
		}
		return r, nil
	})
}

type svcInfo struct {
	Name       string   `json:"name"`
	Label      string   `json:"label,omitempty"`
	State      string   `json:"state"`
	Detail     string   `json:"detail,omitempty"`
	Enabled    bool     `json:"enabled"`
	Configured bool     `json:"configured"`
	Protected  bool     `json:"protected"`
	Actions    []string `json:"actions"`
}

type svcList struct {
	Services []svcInfo `json:"services"`
	Helper   bool      `json:"helper"`
	Problem  string    `json:"problem,omitempty"`
	At       time.Time `json:"time"`
}

// svcCache spares the server from running dozens of rc scripts per window.
type svcCache struct {
	mu   sync.Mutex
	list *svcList
}

const svcTTL = 20 * time.Second

func (a *App) invalidate() {
	a.svc.mu.Lock()
	a.svc.list = nil
	a.svc.mu.Unlock()
}

func (a *App) serviceList(ctx context.Context) *svcList {
	a.svc.mu.Lock()
	defer a.svc.mu.Unlock()
	if l := a.svc.list; l != nil && time.Since(l.At) < svcTTL {
		return l
	}
	// Shared result: one impatient client must not cancel it for the others.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 60*time.Second)
	defer cancel()
	l := &svcList{Services: []svcInfo{}}
	_, err := helper.Call(ctx, a.Cfg.HelperSocket, helper.Request{Op: "ping"})
	l.Helper = err == nil
	enabled, err := services.Enabled(ctx)
	if err != nil {
		l.Problem = "Die Liste der aktivierten Dienste ist hier nicht verfügbar (service -e)."
	}
	for _, s := range a.Cfg.Services {
		i := svcInfo{Name: s.Name, Label: s.Label, Configured: true, Enabled: slices.Contains(enabled, s.Name),
			Protected: config.IsCritical(s.Name), Actions: append([]string{}, s.Actions...)}
		if !l.Helper {
			i.Actions = []string{}
		}
		l.Services = append(l.Services, i)
	}
	for _, n := range enabled {
		if _, known := a.Cfg.Service(n); !known {
			l.Services = append(l.Services, svcInfo{Name: n, Enabled: true, Protected: config.IsCritical(n), Actions: []string{}})
		}
	}
	slots := make(chan struct{}, 2)
	var wg sync.WaitGroup
	for i := range l.Services {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			s := &l.Services[i]
			var out string
			if s.Configured && l.Helper {
				// Some pid files are readable for root only.
				if r, err := helper.Call(ctx, a.Cfg.HelperSocket, helper.Request{Op: "status", Name: s.Name}); err == nil {
					s.State, out = r.State, r.Output
				}
			}
			if s.State == "" {
				st, o := services.Status(ctx, s.Name)
				s.State, out = string(st), o
			}
			if len(out) > 400 {
				out = strings.ToValidUTF8(out[:400], "") + "…"
			}
			s.Detail = out
		})
	}
	wg.Wait()
	l.At = time.Now()
	a.svc.list = l
	return l
}

func (a *App) reportServices(ctx context.Context) []diag.ServiceState {
	out := []diag.ServiceState{}
	for _, s := range a.serviceList(ctx).Services {
		out = append(out, diag.ServiceState{Name: s.Name, State: s.State})
	}
	return out
}

type servicesModule struct{ a *App }

func (m servicesModule) Routes(s *httpx.Server, prefix string) {
	a, read := m.a, httpx.Opt{Role: auth.Viewer}
	s.Handle("GET "+prefix+"/list", read, func(c *httpx.Ctx) (any, error) {
		c.Extend(90 * time.Second)
		return a.serviceList(c.R.Context()), nil
	})
	s.Handle("GET "+prefix+"/processes", read, func(c *httpx.Ctx) (any, error) {
		p, err := a.Info.Procs(c.R.Context())
		return map[string]any{"processes": p}, err
	})
	s.Handle("POST "+prefix+"/{name}/{action}", httpx.Opt{Role: auth.Operator, Confirm: true}, func(c *httpx.Ctx) (any, error) {
		name, action := c.R.PathValue("name"), c.R.PathValue("action")
		svc, known := a.Cfg.Service(name)
		if !known || config.IsCritical(name) || !slices.Contains(svc.Actions, action) {
			c.Audit("service.denied", action+" "+name, nil)
			return nil, httpx.Errf(403, "not_permitted", "Diese Aktion ist für den Dienst nicht freigegeben.")
		}
		c.Extend(2 * time.Minute)
		c.Audit("service."+action, name, nil)
		// Runs to completion even if the phone loses its connection.
		r, err := helper.Call(context.WithoutCancel(c.R.Context()), a.Cfg.HelperSocket,
			helper.Request{Op: "action", Name: name, Action: action, User: c.User.Name})
		a.invalidate()
		if errors.Is(err, helper.ErrUnavailable) {
			return nil, httpx.Errf(503, "helper", "Der ServerDeck-Helper läuft nicht. Prüfe auf dem Server: service serverdeck_helper status.")
		}
		res := map[string]any{"ok": err == nil, "state": r.State, "output": diag.Redact(r.Output)}
		if err != nil {
			a.security("error", "service.failed", c.User.Name, c.Remote(), action+" "+name+": "+err.Error())
		}
		return res, nil
	})
}
