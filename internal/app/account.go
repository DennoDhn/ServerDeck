package app

import (
	"errors"
	"fmt"
	"net/netip"
	"time"

	"github.com/DennoDhn/ServerDeck/internal/auth"
	"github.com/DennoDhn/ServerDeck/internal/eventlog"
	"github.com/DennoDhn/ServerDeck/internal/httpx"
)

var ok = map[string]bool{"ok": true}

func (a *App) security(level, action, user, remote, msg string) {
	a.Log.Add(eventlog.Event{Level: level, Kind: "security", Action: action, User: user, Remote: remote, Msg: msg})
}

func (a *App) throttle(addr netip.Addr) error {
	if d := a.Throttle.Begin(addr); d > 0 {
		return httpx.Errf(429, "throttled", fmt.Sprintf("Zu viele Fehlversuche. Bitte warte %d Minuten.", int(d.Minutes())+1))
	}
	return nil
}

// session is what the interface learns about the signed-in user.
func (a *App) session(s auth.Session, u auth.User) map[string]any {
	res := map[string]any{"user": u.Name, "role": u.Role, "totp": u.TOTP != "", "csrf": s.CSRF, "version": Version,
		"modules": a.modules, "ssh": a.Cfg.SSH, "idle_minutes": a.Cfg.Session.IdleMinutes, "host": a.Cfg.Hostnames[0]}
	if a.certs != nil {
		if t, err := a.certs.Expiry(); err == nil {
			res["cert_expires"] = t
		}
	}
	return res
}

func (a *App) accountRoutes() {
	h := a.HTTP
	own := httpx.Opt{Role: auth.Viewer}
	h.Public("GET /api/health", func(*httpx.Ctx) (any, error) { return ok, nil })
	h.Public("GET /api/session", func(c *httpx.Ctx) (any, error) {
		s, u, in := h.SessionOf(c.R)
		if !in {
			return map[string]any{"user": nil}, nil
		}
		return a.session(s, u), nil
	})
	h.Public("POST /api/login", func(c *httpx.Ctx) (any, error) {
		var in struct{ User, Password, Code string }
		if err := c.JSON(&in); err != nil {
			return nil, err
		}
		addr := httpx.RemoteAddr(c.R)
		if err := a.throttle(addr); err != nil {
			a.security("warn", "login.throttled", "", c.Remote(), "")
			return nil, err
		}
		u, err := a.Users.Authenticate(in.User, in.Password, in.Code)
		switch {
		case errors.Is(err, auth.ErrTOTPNeeded):
			return nil, httpx.Errf(401, "totp_required", "Bitte gib den Einmalcode aus deiner Authenticator-App ein.")
		case errors.Is(err, auth.ErrCredentials):
			// The name is not logged when unknown: people type passwords there.
			name := ""
			if _, known := a.Users.Get(in.User); known {
				name = in.User
			}
			a.security("warn", "login.failed", name, c.Remote(), "")
			return nil, httpx.Errf(401, "credentials", "Benutzername, Passwort oder Einmalcode ist falsch.")
		case err != nil:
			return nil, err
		}
		a.Throttle.Success(addr)
		if old, _, in := h.SessionOf(c.R); in {
			a.Sessions.Delete(old)
		}
		tok, s := a.Sessions.Create(u, c.Remote(), c.R.UserAgent())
		h.SetCookie(c.W, tok)
		a.security("info", "login.ok", u.Name, c.Remote(), "")
		return a.session(s, u), nil
	})
	h.Handle("POST /api/logout", own, func(c *httpx.Ctx) (any, error) {
		a.Sessions.Delete(c.Sess)
		h.SetCookie(c.W, "")
		c.W.Header().Set("Clear-Site-Data", `"cookies"`)
		c.Audit("logout", "", nil)
		return ok, nil
	})
	// check verifies the password again, with the same throttle as the login.
	check := func(c *httpx.Ctx, pw string) error {
		addr := httpx.RemoteAddr(c.R)
		if err := a.throttle(addr); err != nil {
			return err
		}
		if !a.Users.VerifyPasswordOnly(c.User.Name, pw) {
			a.security("warn", "confirm.failed", c.User.Name, c.Remote(), "")
			return httpx.Errf(403, "credentials", "Das Passwort ist falsch.")
		}
		a.Throttle.Success(addr)
		return nil
	}
	h.Handle("POST /api/confirm", own, func(c *httpx.Ctx) (any, error) {
		var in struct{ Password string }
		if err := c.JSON(&in); err != nil {
			return nil, err
		}
		if err := check(c, in.Password); err != nil {
			return nil, err
		}
		a.Sessions.Confirm(c.Sess)
		return map[string]any{"seconds": int(auth.ConfirmWindow.Seconds())}, nil
	})
	changed := func(c *httpx.Ctx, action string) (any, error) {
		u, _ := a.Users.Get(c.User.Name)
		a.Sessions.Rebind(c.Sess, u)
		c.Audit(action, "", nil)
		return ok, nil
	}
	h.Handle("POST /api/account/password", own, func(c *httpx.Ctx) (any, error) {
		var in struct{ Current, New string }
		if err := c.JSON(&in); err != nil {
			return nil, err
		}
		if err := auth.CheckPasswordPolicy(c.User.Name, in.New); err != nil {
			return nil, httpx.BadRequest(err.Error() + ".")
		}
		if err := check(c, in.Current); err != nil {
			return nil, err
		}
		if err := a.Users.SetPassword(c.User.Name, in.New); err != nil {
			return nil, err
		}
		return changed(c, "account.password")
	})
	h.Handle("POST /api/account/totp/new", httpx.Opt{Role: auth.Viewer, Confirm: true}, func(c *httpx.Ctx) (any, error) {
		secret, url, err := auth.NewTOTP(a.Cfg.Hostnames[0], c.User.Name)
		return map[string]string{"secret": secret, "url": url}, err
	})
	h.Handle("POST /api/account/totp", httpx.Opt{Role: auth.Viewer, Confirm: true}, func(c *httpx.Ctx) (any, error) {
		var in struct{ Secret, Code string } // an empty secret switches it off
		if err := c.JSON(&in); err != nil {
			return nil, err
		}
		if in.Secret != "" && len(in.Secret) < 16 {
			return nil, httpx.BadRequest("Der Schlüssel ist ungültig.")
		}
		if err := a.Users.SetTOTP(c.User.Name, in.Secret, in.Code); errors.Is(err, auth.ErrCredentials) {
			return nil, httpx.BadRequest("Der Einmalcode stimmt nicht. Prüfe auch die Uhrzeit von Server und iPhone.")
		} else if err != nil {
			return nil, err
		}
		if in.Secret == "" {
			return changed(c, "account.totp.off")
		}
		return changed(c, "account.totp.on")
	})
	h.Handle("GET /api/account/sessions", own, func(c *httpx.Ctx) (any, error) {
		type item struct {
			ID      string    `json:"id"`
			Remote  string    `json:"remote"`
			Agent   string    `json:"agent"`
			Created time.Time `json:"created"`
			Seen    time.Time `json:"last_seen"`
			Current bool      `json:"current"`
		}
		out := []item{}
		for _, s := range a.Sessions.ForUser(c.User.Name) {
			out = append(out, item{s.ID, s.Remote, s.Agent, s.Created, s.LastSeen, s.ID == c.Sess.ID})
		}
		return map[string]any{"sessions": out}, nil
	})
	h.Handle("DELETE /api/account/sessions/{id}", own, func(c *httpx.Ctx) (any, error) {
		if !a.Sessions.DeleteID(c.User.Name, c.R.PathValue("id")) {
			return nil, httpx.NotFound("Diese Sitzung gibt es nicht mehr.")
		}
		c.Audit("session.revoke", "", nil)
		return ok, nil
	})
}
