package app

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/DennoDhn/ServerDeck/internal/auth"
	"github.com/DennoDhn/ServerDeck/internal/config"
	"github.com/DennoDhn/ServerDeck/internal/diag"
)

const pw = "korrekt-Pferd-Batterie"

type client struct {
	t      *testing.T
	h      http.Handler
	cookie string
	csrf   string
	remote string
	hdr    map[string]string
}

func (c *client) raw(method, path string, body io.Reader) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://nas.local"+path, body)
	r.RemoteAddr = c.remote
	if c.cookie != "" {
		r.Header.Set("Cookie", c.cookie)
	}
	if c.csrf != "" {
		r.Header.Set("X-CSRF-Token", c.csrf)
	}
	for k, v := range c.hdr {
		if k == "Host" {
			r.Host = v
		} else {
			r.Header.Set(k, v)
		}
	}
	w := httptest.NewRecorder()
	c.h.ServeHTTP(w, r)
	return w
}

func (c *client) do(method, path string, body any, want int) map[string]any {
	c.t.Helper()
	var rd io.Reader = http.NoBody
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	w := c.raw(method, path, rd)
	if w.Code != want {
		c.t.Errorf("%s %s: %d (want %d) %s", method, path, w.Code, want, w.Body)
	}
	var v map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &v)
	return v
}

func setup(t *testing.T) (*App, func() *client, string) {
	t.Helper()
	d := t.TempDir()
	root := filepath.Join(d, "srv")
	for _, p := range []string{root, filepath.Join(d, "data", "state"), filepath.Join(d, "log"), filepath.Join(d, "etc")} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cfg := map[string]any{"schema": 1, "listen": []string{"127.0.0.1:0"}, "hostnames": []string{"nas.local"},
		"data_dir": filepath.Join(d, "data"), "log_dir": filepath.Join(d, "log"), "helper_socket": filepath.Join(d, "none.sock"),
		"roots":    []any{map[string]any{"id": "p", "name": "Projekt", "path": root, "writable": true}},
		"services": []any{map[string]any{"name": "nginx", "actions": []string{"restart"}}, map[string]any{"name": "sshd"}},
		"logs":     []any{map[string]any{"id": "app", "name": "App", "path": filepath.Join(root, "app.log")}},
		"backup":   map[string]any{"keep": 3, "max_total_mb": 10, "sets": []any{map[string]any{"id": "alles", "name": "Alles", "root": "p", "paths": []string{"."}}}},
		"limits":   map[string]any{"upload_mb": 1, "edit_kb": 64, "min_free_mb": 0, "versions_mb": 10, "versions_per_file": 5, "memory_mb": 64}}
	b, _ := json.Marshal(cfg)
	p := filepath.Join(d, "etc", "c.json")
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(p)
	if err != nil {
		t.Fatal(err)
	}
	a, err := New(c, fstest.MapFS{"index.html": {Data: []byte("<html>")}, "sw.js": {Data: []byte("const B='__BUILD__',A=[\"__ASSETS__\"]")}, "js/a.js": {Data: []byte("1")}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Log.Close)
	for n, r := range map[string]auth.Role{"anna": auth.Admin, "otto": auth.Operator, "vera": auth.Viewer} {
		if err := a.Users.Add(n, r, pw); err != nil {
			t.Fatal(err)
		}
	}
	h := a.HTTP.Root()
	n := 0
	return a, func() *client {
		n++
		return &client{t: t, h: h, remote: "192.168.1." + string(rune('0'+n)) + ":999"}
	}, root
}

func (c *client) login(user string) *client {
	c.t.Helper()
	w := c.raw("POST", "/api/login", strings.NewReader(`{"user":"`+user+`","password":"`+pw+`"}`))
	if w.Code != 200 {
		c.t.Fatal(w.Code, w.Body)
	}
	var v map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &v)
	c.csrf = v["csrf"].(string)
	set := w.Header().Get("Set-Cookie")
	if !strings.Contains(set, "HttpOnly") || !strings.Contains(set, "SameSite=Strict") {
		c.t.Error(set)
	}
	c.cookie, _, _ = strings.Cut(set, ";")
	return c
}

func TestPerimeter(t *testing.T) {
	_, newClient, _ := setup(t)
	c := newClient()
	w := c.raw("GET", "/", nil)
	if w.Code != 200 || !strings.Contains(w.Header().Get("Content-Security-Policy"), "script-src 'self'") || strings.Contains(w.Header().Get("Content-Security-Policy"), "unsafe") {
		t.Error(w.Code, w.Header())
	}
	c.remote = "8.8.8.8:1"
	c.do("GET", "/api/health", nil, 403)
	c.remote = "192.168.1.2:1"
	c.hdr = map[string]string{"Host": "evil.example"}
	c.do("GET", "/api/health", nil, 421)
	c.hdr = map[string]string{"Origin": "https://evil.example", "Sec-Fetch-Site": "cross-site"}
	c.do("POST", "/api/login", map[string]string{"user": "anna", "password": pw}, 403)
	c.hdr = nil
	c.do("GET", "/etc/passwd", nil, 404)
	c.do("GET", "/ca.crt", nil, 404)
}

// Every API route must reject anonymous visitors, wrong CSRF tokens and roles
// below its requirement. The list is explicit so that a new route has to be added.
func TestAuthorisation(t *testing.T) {
	_, newClient, _ := setup(t)
	type rt struct {
		m, p string
		min  auth.Role
	}
	routes := []rt{
		{"GET", "/api/system/live", "viewer"}, {"GET", "/api/system/static", "viewer"}, {"GET", "/api/system/updates", "viewer"}, {"POST", "/api/system/check-release", "operator"},
		{"GET", "/api/services/list", "viewer"}, {"GET", "/api/services/processes", "viewer"}, {"POST", "/api/services/nginx/restart", "operator"},
		{"GET", "/api/files/roots", "viewer"}, {"GET", "/api/files/list?root=p", "viewer"}, {"PUT", "/api/files/upload?root=p&path=x", "operator"}, {"POST", "/api/files/save", "operator"},
		{"POST", "/api/files/mkdir", "operator"}, {"POST", "/api/files/rename", "operator"}, {"POST", "/api/files/delete", "operator"}, {"POST", "/api/files/restore", "operator"},
		{"GET", "/api/workflows/items", "viewer"}, {"POST", "/api/workflows/items", "operator"}, {"POST", "/api/workflows/parse", "operator"},
		{"PUT", "/api/workflows/items/0123456789abcdef", "operator"}, {"DELETE", "/api/workflows/items/0123456789abcdef", "operator"},
		{"GET", "/api/diagnostics/sources", "viewer"}, {"GET", "/api/diagnostics/log/app", "operator"}, {"GET", "/api/diagnostics/events", "admin"},
		{"GET", "/api/diagnostics/report", "admin"}, {"GET", "/api/diagnostics/export/serverdeck?format=txt", "admin"},
		{"GET", "/api/backup/list", "viewer"}, {"POST", "/api/backup/create", "operator"}, {"POST", "/api/backup/x/restore", "admin"}, {"DELETE", "/api/backup/x", "admin"},
		{"POST", "/api/account/password", "viewer"}, {"POST", "/api/logout", "viewer"},
	}
	anon := newClient()
	users := map[auth.Role]*client{"viewer": newClient().login("vera"), "operator": newClient().login("otto"), "admin": newClient().login("anna")}
	for _, r := range routes {
		anon.do(r.m, r.p, nil, 401)
		for role, c := range users {
			if !role.Allows(r.min) {
				if v := c.do(r.m, r.p, nil, 403); v["error"] != "forbidden" {
					t.Errorf("%s %s as %s: %v", r.m, r.p, role, v)
				}
			} else if r.m != "GET" {
				bad := *c
				bad.csrf = "x"
				if v := bad.do(r.m, r.p, nil, 403); v["error"] != "csrf" {
					t.Errorf("%s %s: %v", r.m, r.p, v)
				}
			}
		}
	}
}

func TestLoginThrottle(t *testing.T) {
	a, newClient, _ := setup(t)
	c := newClient()
	for range 5 {
		c.do("POST", "/api/login", map[string]string{"user": "anna", "password": "falsch"}, 401)
	}
	c.do("POST", "/api/login", map[string]string{"user": "anna", "password": pw}, 429)
	newClient().login("anna")
	ev, _ := a.Log.Read(100, nil)
	b, _ := json.Marshal(ev)
	if !strings.Contains(string(b), "login.failed") || strings.Contains(string(b), pw) {
		t.Error("audit log", string(b))
	}
}

func TestConfirmation(t *testing.T) {
	a, newClient, _ := setup(t)
	c := newClient().login("anna")
	now := a.Sessions.Now
	later := now().Add(auth.ConfirmWindow + 1)
	a.Sessions.Now = func() time.Time { return later }
	if v := c.do("POST", "/api/services/nginx/restart", nil, 403); v["error"] != "confirm_required" {
		t.Error(v)
	}
	c.do("POST", "/api/confirm", map[string]string{"password": "falsch"}, 403)
	c.do("POST", "/api/confirm", map[string]string{"password": pw}, 200)
	if v := c.do("POST", "/api/services/nginx/restart", nil, 503); v["error"] != "helper" { // no helper in this test
		t.Error(v)
	}
	c.do("POST", "/api/services/sshd/restart", nil, 403)
	c.do("POST", "/api/services/nginx/stop", nil, 403)
	c.do("POST", "/api/services/unknown/restart", nil, 403)
}

func TestFilesOverHTTP(t *testing.T) {
	_, newClient, root := setup(t)
	c := newClient().login("otto")
	if w := c.raw("PUT", "/api/files/upload?root=p&path=a%20b.txt", strings.NewReader("hallo")); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	if w := c.raw("PUT", "/api/files/upload?root=p&path=a%20b.txt", strings.NewReader("x")); w.Code != 409 {
		t.Error("silent overwrite", w.Code)
	}
	if w := c.raw("PUT", "/api/files/upload?root=p&path=big", bytes.NewReader(make([]byte, 1<<20+1))); w.Code != 413 {
		t.Error("size limit", w.Code)
	}
	if w := c.raw("PUT", "/api/files/upload?root=p&path=big2", io.NopCloser(io.LimitReader(zero{}, 1<<20+1))); w.Code != 413 {
		t.Error("size limit for chunked uploads", w.Code, w.Body)
	}
	c.do("GET", "/api/files/text?root=p&path=../etc/c.json", nil, 400)
	tx := c.do("GET", "/api/files/text?root=p&path=a%20b.txt", nil, 200)
	c.do("POST", "/api/files/save", map[string]any{"root": "p", "path": "a b.txt", "content": "neu", "sha256": tx["sha256"]}, 200)
	c.do("POST", "/api/files/save", map[string]any{"root": "p", "path": "a b.txt", "content": "alt", "sha256": tx["sha256"]}, 409)
	w := c.raw("GET", "/api/files/download?root=p&path=a%20b.txt", nil)
	if w.Body.String() != "neu" || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment") || w.Header().Get("Content-Type") != "application/octet-stream" {
		t.Error(w.Body, w.Header())
	}
	w = c.raw("GET", "/api/files/zip?root=p&path=a%20b.txt", nil)
	z, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil || len(z.File) != 1 || z.File[0].Name != "a b.txt" {
		t.Error(err)
	}
	if v := c.do("POST", "/api/files/delete", map[string]any{"root": "p", "paths": []string{"a b.txt"}}, 200); v["results"] == nil {
		t.Error(v)
	}
	if fs, _ := os.ReadDir(root); len(fs) != 0 {
		t.Error("leftovers", fs)
	}
}

type zero struct{}

func (zero) Read(p []byte) (int, error) { return len(p), nil }

func TestReportIsMasked(t *testing.T) {
	_, newClient, root := setup(t)
	secret := strings.Repeat("Zz9", 8)
	if err := os.WriteFile(filepath.Join(root, "app.log"), []byte("Dec 25 10:00:00 nas app: error password="+secret+" from 192.168.7.7\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := newClient().login("anna")
	w := c.raw("GET", "/api/diagnostics/report?anon=1", nil)
	z, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil {
		t.Fatal(err, w.Body)
	}
	names := map[string]bool{}
	for _, f := range z.File {
		names[f.Name] = true
		r, _ := f.Open()
		b, _ := io.ReadAll(r)
		if bytes.Contains(b, []byte(secret)) || bytes.Contains(b, []byte("192.168.7.7")) || bytes.Contains(b, []byte(c.csrf)) {
			t.Errorf("%s leaks data", f.Name)
		}
		if strings.HasSuffix(f.Name, ".json") && !json.Valid(b) {
			t.Error("invalid JSON", f.Name)
		}
	}
	if !names["bericht.md"] || !names["bericht.json"] || !names["prozesse.csv"] || !names["protokolle/app.txt"] {
		t.Error(names)
	}
	for _, f := range []string{"txt", "json", "csv"} {
		if w := c.raw("GET", "/api/diagnostics/export/app?format="+f, nil); w.Code != 200 || strings.Contains(w.Body.String(), secret) || !strings.Contains(w.Body.String(), diag.Mask) {
			t.Error(f, w.Code, w.Body)
		}
	}
	if v := c.do("GET", "/api/diagnostics/log/app", nil, 200); len(v["lines"].([]any)) != 1 {
		t.Error(v)
	}
}

func TestWorkflowConflict(t *testing.T) {
	_, newClient, _ := setup(t)
	c := newClient().login("otto")
	w := c.do("POST", "/api/workflows/items", map[string]string{"title": "Test", "source": "```sh\nrm -rf /tmp/x\n```"}, 200)
	p := "/api/workflows/items/" + w["id"].(string)
	steps := w["steps"].([]any)
	delete(steps[0].(map[string]any), "risks") // a client cannot hide a warning
	in := map[string]any{"title": "Test", "rev": 1, "steps": steps}
	v := c.do("PUT", p, in, 200)
	if v["steps"].([]any)[0].(map[string]any)["risks"] == nil {
		t.Error("warning lost")
	}
	c.do("PUT", p, in, 409)
	if w := c.raw("GET", p+"/export?format=md", nil); !strings.Contains(w.Body.String(), "rm -rf") {
		t.Error(w.Body)
	}
	c.do("DELETE", p, nil, 200)
	c.do("GET", p, nil, 404)
}

func TestLogoutAndPasswordChange(t *testing.T) {
	_, newClient, _ := setup(t)
	a, b := newClient().login("anna"), newClient().login("anna")
	a.do("POST", "/api/account/password", map[string]string{"current": pw, "new": "ganz-anderes-Wort"}, 200)
	a.do("GET", "/api/system/static", nil, 200)
	b.do("GET", "/api/system/static", nil, 401)
	a.do("POST", "/api/logout", nil, 200)
	a.do("GET", "/api/system/static", nil, 401)
}

func TestAssets(t *testing.T) {
	_, newClient, _ := setup(t)
	c := newClient()
	w := c.raw("GET", "/sw.js", nil)
	if s := w.Body.String(); strings.Contains(s, "__") || !strings.Contains(s, `["/","/js/a.js"]`) {
		t.Error(s)
	}
	c.hdr = map[string]string{"If-None-Match": w.Header().Get("ETag")}
	if w := c.raw("GET", "/sw.js", nil); w.Code != 304 {
		t.Error(w.Code)
	}
}
