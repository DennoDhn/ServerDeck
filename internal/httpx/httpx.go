// Package httpx contains the HTTP plumbing: security middleware, typed errors
// and the router on which modules register their routes.
package httpx

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/DennoDhn/ServerDeck/internal/auth"
	"github.com/DennoDhn/ServerDeck/internal/config"
	"github.com/DennoDhn/ServerDeck/internal/eventlog"
	"github.com/DennoDhn/ServerDeck/internal/fsutil"
)

// Error is safe to show to the user.
type Error struct {
	Status int
	Code   string
	Msg    string
}

func (e *Error) Error() string { return e.Code + ": " + e.Msg }

func Errf(status int, code, msg string) *Error { return &Error{status, code, msg} }

func BadRequest(msg string) *Error { return Errf(400, "bad_request", msg) }
func NotFound(msg string) *Error   { return Errf(404, "not_found", msg) }
func Conflict(code, msg string) *Error {
	return Errf(409, code, msg)
}

// Ctx is what a handler gets to work with.
type Ctx struct {
	W    http.ResponseWriter
	R    *http.Request
	User auth.User
	Sess auth.Session
	S    *Server
}

func (c *Ctx) Query(k string) string { return c.R.URL.Query().Get(k) }

func (c *Ctx) Remote() string { return RemoteAddr(c.R).String() }

// Audit records a security-relevant action of the signed-in user.
func (c *Ctx) Audit(action, msg string, data map[string]any) {
	c.S.Log.Add(eventlog.Event{Level: "info", Kind: "security", Action: action, User: c.User.Name,
		Remote: c.Remote(), Msg: msg, Data: data})
}

func (c *Ctx) JSON(v any) error {
	d := json.NewDecoder(c.R.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return Errf(413, "too_large", "Die Anfrage ist zu groß.")
		}
		return BadRequest("Die Anfrage ist ungültig.")
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return BadRequest("Die Anfrage ist ungültig.")
	}
	return nil
}

// Extend moves the connection deadlines, for transfers that legitimately take long.
func (c *Ctx) Extend(d time.Duration) {
	rc := http.NewResponseController(c.W)
	_ = rc.SetReadDeadline(time.Now().Add(d))
	_ = rc.SetWriteDeadline(time.Now().Add(d))
}

type rollingWriter struct {
	c    *Ctx
	last time.Time
}

func (w *rollingWriter) Write(p []byte) (int, error) {
	if time.Since(w.last) > 5*time.Second {
		w.c.Extend(time.Minute)
		w.last = time.Now()
	}
	return w.c.W.Write(p)
}

// Stream returns a writer that keeps the connection alive while data flows.
func (c *Ctx) Stream() io.Writer { return &rollingWriter{c: c} }

type rollingBody struct {
	c    *Ctx
	r    io.Reader
	last time.Time
}

func (b *rollingBody) Read(p []byte) (int, error) {
	if time.Since(b.last) > 5*time.Second {
		b.c.Extend(time.Minute)
		b.last = time.Now()
	}
	return b.r.Read(p)
}

func (c *Ctx) Body(limit int64) io.Reader {
	return &rollingBody{c: c, r: http.MaxBytesReader(c.W, c.R.Body, limit)}
}

// Attachment sets headers for a download that must never render in our origin.
func (c *Ctx) Attachment(name, ctype string) {
	h := c.W.Header()
	h.Set("Content-Type", ctype)
	h.Set("Content-Disposition", "attachment; filename*=UTF-8''"+pathEscape(name))
}

func pathEscape(s string) string {
	const hexd = "0123456789ABCDEF"
	var b strings.Builder
	for i := range len(s) {
		ch := s[i]
		if ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || strings.IndexByte("-._~", ch) >= 0 {
			b.WriteByte(ch)
		} else {
			b.WriteByte('%')
			b.WriteByte(hexd[ch>>4])
			b.WriteByte(hexd[ch&15])
		}
	}
	return b.String()
}

type Handler func(*Ctx) (any, error)

// Opt describes what a route demands beyond a valid session.
type Opt struct {
	Role    auth.Role
	Confirm bool  // needs a recent password confirmation
	Body    int64 // JSON body limit, default 64 KiB; <0: the handler limits it itself
}

type Server struct {
	Cfg      *config.Config
	Log      *eventlog.Log
	Users    *auth.Store
	Sessions *auth.Sessions
	Mux      *http.ServeMux

	limiter limiter
	cop     *http.CrossOriginProtection
}

func New(cfg *config.Config, log *eventlog.Log, users *auth.Store, sess *auth.Sessions) *Server {
	return &Server{Cfg: cfg, Log: log, Users: users, Sessions: sess, Mux: http.NewServeMux(),
		limiter: limiter{m: map[netip.Prefix]*tokens{}}, cop: http.NewCrossOriginProtection()}
}

func (s *Server) CookieName() string {
	if s.Cfg.TLS != nil {
		return "__Host-serverdeck"
	}
	return "serverdeck-local"
}

func (s *Server) SetCookie(w http.ResponseWriter, tok string) {
	c := &http.Cookie{Name: s.CookieName(), Value: tok, Path: "/", HttpOnly: true,
		Secure: s.Cfg.TLS != nil, SameSite: http.SameSiteStrictMode, MaxAge: s.Cfg.Session.MaxHours * 3600}
	if tok == "" {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

func (s *Server) SessionOf(r *http.Request) (auth.Session, auth.User, bool) {
	c, err := r.Cookie(s.CookieName())
	if err != nil {
		return auth.Session{}, auth.User{}, false
	}
	return s.Sessions.Get(c.Value, s.Users.Get)
}

func mutating(m string) bool { return m != http.MethodGet && m != http.MethodHead }

// Public registers a route that works without a session.
func (s *Server) Public(pattern string, h Handler) {
	s.Mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		s.run(&Ctx{W: w, R: r, S: s}, h)
	})
}

// Handle registers an authenticated route.
func (s *Server) Handle(pattern string, o Opt, h Handler) {
	if !o.Role.Valid() {
		panic("route without a valid role: " + pattern)
	}
	if o.Body == 0 {
		o.Body = 64 << 10
	}
	s.Mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		sess, user, ok := s.SessionOf(r)
		c := &Ctx{W: w, R: r, User: user, Sess: sess, S: s}
		if o.Body > 0 {
			r.Body = http.MaxBytesReader(w, r.Body, o.Body)
		}
		s.run(c, func(c *Ctx) (any, error) {
			switch {
			case !ok:
				return nil, Errf(401, "login_required", "Bitte melde dich an.")
			case mutating(r.Method) && !sess.CheckCSRF(r.Header.Get("X-CSRF-Token")):
				return nil, Errf(403, "csrf", "Die Sicherheitsprüfung der Anfrage ist fehlgeschlagen. Lade die Seite neu.")
			case !user.Role.Allows(o.Role):
				c.Audit("access.denied", r.Method+" "+r.URL.Path, nil)
				return nil, Errf(403, "forbidden", "Dafür fehlt deinem Konto die Berechtigung.")
			case o.Confirm && !s.Sessions.Confirmed(sess):
				return nil, Errf(403, "confirm_required", "Bitte bestätige die Aktion mit deinem Passwort.")
			}
			return h(c)
		})
	})
}

func (s *Server) run(c *Ctx, h Handler) {
	v, err := h(c)
	if err != nil {
		s.fail(c, err)
		return
	}
	if v != nil {
		WriteJSON(c.W, c.R, 200, v)
	}
}

func (s *Server) fail(c *Ctx, err error) {
	var e *Error
	if !errors.As(err, &e) {
		id := fsutil.RandHex(4)
		s.Log.Add(eventlog.Event{Level: "error", Kind: "app", Action: "http.error", User: c.User.Name,
			Msg: err.Error(), Data: map[string]any{"id": id, "route": c.R.Pattern}})
		e = Errf(500, "internal", "Interner Fehler. Details stehen in der Diagnose unter der Kennung "+id+".")
	}
	c.W.Header().Del("Content-Disposition")
	WriteJSON(c.W, c.R, e.Status, map[string]any{"error": e.Code, "message": e.Msg})
}

func WriteJSON(w http.ResponseWriter, r *http.Request, status int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		http.Error(w, `{"error":"internal"}`, 500)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	if len(b) > 4096 && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		h.Set("Content-Encoding", "gzip")
		w.WriteHeader(status)
		z, _ := gzip.NewWriterLevel(w, gzip.BestSpeed)
		_, _ = z.Write(b)
		_ = z.Close()
		return
	}
	h.Set("Content-Length", strconv.Itoa(len(b)))
	w.WriteHeader(status)
	_, _ = w.Write(b)
}

func RemoteAddr(r *http.Request) netip.Addr {
	ap, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}
	}
	return ap.Addr().Unmap()
}

const csp = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; " +
	"manifest-src 'self'; worker-src 'self'; form-action 'none'; base-uri 'none'; frame-ancestors 'none'"

// Root wraps the mux with everything that applies to every request.
func (s *Server) Root() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		h.Set("Cache-Control", "no-store")
		if s.Cfg.TLS != nil {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		defer func() {
			if p := recover(); p != nil {
				if p == http.ErrAbortHandler { //nolint:errorlint // sentinel by contract
					panic(p)
				}
				s.Log.Add(eventlog.Event{Level: "error", Kind: "app", Action: "http.panic", Msg: sprint(p)})
				WriteJSON(w, r, 500, map[string]any{"error": "internal", "message": "Interner Fehler."})
			}
		}()
		remote := RemoteAddr(r)
		deny := func(st int, code, msg string) {
			WriteJSON(w, r, st, map[string]any{"error": code, "message": msg})
		}
		if !s.Cfg.AllowedAddr(remote) {
			deny(403, "network", "Zugriff aus diesem Netz ist nicht erlaubt.")
			return
		}
		// Rejecting unknown Host headers defeats DNS rebinding.
		if !s.knownHost(r.Host) {
			deny(421, "host", "Unbekannter Hostname. Ergänze ihn unter \"hostnames\" in der Konfiguration.")
			return
		}
		if err := s.cop.Check(r); err != nil {
			deny(403, "cross_origin", "Anfragen von anderen Webseiten sind nicht erlaubt.")
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") && !s.limiter.allow(remote) {
			h.Set("Retry-After", "2")
			deny(429, "rate_limited", "Zu viele Anfragen. Bitte warte kurz.")
			return
		}
		s.Mux.ServeHTTP(w, r)
	})
}

func (s *Server) knownHost(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.Trim(host, "[]"), ".")
	return slices.ContainsFunc(s.Cfg.Hostnames, func(k string) bool { return strings.EqualFold(k, host) })
}

type tokens struct {
	n    float64
	last time.Time
}

// limiter is a token bucket per client: 25 requests/s sustained, bursts of 100.
type limiter struct {
	mu sync.Mutex
	m  map[netip.Prefix]*tokens
}

func (l *limiter) allow(a netip.Addr) bool {
	bits := 32
	if a.Is6() {
		bits = 64
	}
	k, _ := a.WithZone("").Prefix(bits)
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	t := l.m[k]
	if t == nil {
		if len(l.m) > 1000 {
			clear(l.m)
		}
		t = &tokens{n: 100, last: now}
		l.m[k] = t
	}
	t.n = min(100, t.n+now.Sub(t.last).Seconds()*25)
	t.last = now
	if t.n < 1 {
		return false
	}
	t.n--
	return true
}

func sprint(v any) string {
	if e, ok := v.(error); ok {
		return e.Error()
	}
	if s, ok := v.(string); ok {
		return s
	}
	b, _ := json.Marshal(v)
	return string(b)
}
