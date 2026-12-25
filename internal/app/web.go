package app

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"
)

type asset struct {
	raw, gz []byte
	ctype   string
	etag    string
}

var ctypes = map[string]string{".html": "text/html; charset=utf-8", ".css": "text/css; charset=utf-8",
	".js": "text/javascript; charset=utf-8", ".svg": "image/svg+xml", ".png": "image/png",
	".webmanifest": "application/manifest+json"}

// webRoutes loads the interface into memory. The service worker gets a cache
// name derived from all files, so any change leads to a clean, complete update.
func (a *App) webRoutes(web fs.FS) error {
	raw := map[string][]byte{}
	h := sha256.New()
	names := []string{}
	err := fs.WalkDir(web, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || ctypes[path.Ext(p)] == "" {
			return err
		}
		b, err := fs.ReadFile(web, p)
		if err != nil {
			return err
		}
		raw[p] = b
		h.Write([]byte(p))
		h.Write(b)
		if p != "sw.js" && p != "index.html" {
			names = append(names, "/"+p)
		}
		return nil
	})
	if err != nil {
		return err
	}
	list, _ := json.Marshal(append([]string{"/"}, names...))
	build := Version + "-" + hex.EncodeToString(h.Sum(nil))[:10]
	raw["sw.js"] = []byte(strings.NewReplacer("__BUILD__", build, `["__ASSETS__"]`, string(list)).Replace(string(raw["sw.js"])))

	assets := map[string]*asset{}
	for p, b := range raw {
		s := sha256.Sum256(b)
		x := &asset{raw: b, ctype: ctypes[path.Ext(p)], etag: `"` + hex.EncodeToString(s[:8]) + `"`}
		if path.Ext(p) != ".png" {
			var z bytes.Buffer
			w, _ := gzip.NewWriterLevel(&z, gzip.BestCompression)
			_, _ = w.Write(b)
			_ = w.Close()
			x.gz = z.Bytes()
		}
		assets["/"+p] = x
	}
	assets["/"] = assets["/index.html"]

	a.HTTP.Mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		x := assets[r.URL.Path]
		if x == nil {
			http.Error(w, "404", http.StatusNotFound)
			return
		}
		hd := w.Header()
		hd.Set("Content-Type", x.ctype)
		hd.Set("Cache-Control", "no-cache")
		hd.Set("ETag", x.etag)
		if r.Header.Get("If-None-Match") == x.etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		b := x.raw
		if x.gz != nil {
			hd.Set("Vary", "Accept-Encoding")
			if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
				hd.Set("Content-Encoding", "gzip")
				b = x.gz
			}
		}
		_, _ = w.Write(b)
	})
	a.HTTP.Mux.HandleFunc("GET /ca.crt", func(w http.ResponseWriter, _ *http.Request) {
		if a.Cfg.TLS == nil || a.Cfg.TLS.CA == "" {
			http.Error(w, "404", http.StatusNotFound)
			return
		}
		b, err := os.ReadFile(a.Cfg.TLS.CA)
		if err != nil || !bytes.HasPrefix(b, []byte("-----BEGIN CERTIFICATE-----")) {
			http.Error(w, "404", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/x-x509-ca-cert")
		w.Header().Set("Content-Disposition", `attachment; filename="serverdeck-ca.crt"`)
		_, _ = w.Write(b)
	})
	return nil
}
