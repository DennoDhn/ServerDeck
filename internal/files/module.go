package files

import (
	"archive/zip"
	"compress/flate"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/DennoDhn/ServerDeck/internal/auth"
	"github.com/DennoDhn/ServerDeck/internal/httpx"
)

type rootInfo struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Writable bool   `json:"writable"`
	OK       bool   `json:"ok"`
	Problem  string `json:"problem,omitempty"`
}

// Routes registers the file manager below prefix.
func (m *Manager) Routes(s *httpx.Server, prefix string) {
	read, write := httpx.Opt{Role: auth.Viewer}, httpx.Opt{Role: auth.Operator}
	q := func(c *httpx.Ctx) (string, string) { return c.Query("root"), c.Query("path") }

	s.Handle("GET "+prefix+"/roots", read, func(*httpx.Ctx) (any, error) {
		out := []rootInfo{}
		for _, r := range m.cfg.Roots {
			i := rootInfo{ID: r.ID, Name: r.Name, Writable: r.Writable, OK: true}
			if _, err := m.List(r.ID, "."); err != nil {
				i.OK = false
				var e *httpx.Error
				if errors.As(err, &e) {
					i.Problem = e.Msg
				}
			}
			out = append(out, i)
		}
		return map[string]any{"roots": out, "upload_max": m.cfg.Limits.UploadMB << 20, "edit_max": m.cfg.Limits.EditKB << 10}, nil
	})
	s.Handle("GET "+prefix+"/list", read, func(c *httpx.Ctx) (any, error) {
		id, p := q(c)
		return m.List(id, p)
	})
	s.Handle("GET "+prefix+"/search", read, func(c *httpx.Ctx) (any, error) {
		id, p := q(c)
		term := strings.TrimSpace(c.Query("q"))
		if len(term) < 2 || len(term) > 100 {
			return nil, httpx.BadRequest("Der Suchbegriff braucht mindestens zwei Zeichen.")
		}
		return m.Search(c.R.Context(), id, p, term)
	})
	s.Handle("GET "+prefix+"/text", read, func(c *httpx.Ctx) (any, error) {
		id, p := q(c)
		return m.ReadText(id, p)
	})
	s.Handle("GET "+prefix+"/checksum", read, func(c *httpx.Ctx) (any, error) {
		id, p := q(c)
		c.Extend(10 * time.Minute)
		h, err := m.Checksum(c.R.Context(), id, p)
		return map[string]string{"sha256": h}, err
	})
	s.Handle("GET "+prefix+"/history", read, func(c *httpx.Ctx) (any, error) {
		id, p := q(c)
		v, err := m.History(id, p)
		return map[string]any{"versions": v}, err
	})
	s.Handle("GET "+prefix+"/recent", read, func(c *httpx.Ctx) (any, error) {
		return map[string]any{"versions": m.Recent(c.Query("root"))}, nil
	})
	s.Handle("GET "+prefix+"/version", read, func(c *httpx.Ctx) (any, error) {
		id, p := q(c)
		rd, _, err := m.OpenVersion(id, p, c.Query("version"))
		if err != nil {
			return nil, err
		}
		defer rd.Close()
		c.Attachment(path.Base(p), "application/octet-stream")
		_, err = io.Copy(c.Stream(), rd)
		return nil, aborted(err)
	})
	s.Handle("GET "+prefix+"/download", read, func(c *httpx.Ctx) (any, error) {
		id, p := q(c)
		f, st, err := m.Open(id, p)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		c.Attachment(path.Base(p), "application/octet-stream")
		// ServeContent provides ranges, so an interrupted download can resume.
		http.ServeContent(rolling{c.W, c.Stream()}, c.R, "", st.ModTime(), f)
		return nil, nil
	})
	s.Handle("GET "+prefix+"/zip", read, func(c *httpx.Ctx) (any, error) {
		return nil, m.zip(c, c.Query("root"), c.R.URL.Query()["path"])
	})

	s.Handle("PUT "+prefix+"/upload", httpx.Opt{Role: auth.Operator, Body: -1}, func(c *httpx.Ctx) (any, error) {
		id, p := q(c)
		limit := m.cfg.Limits.UploadMB << 20
		if c.R.ContentLength > limit {
			return nil, httpx.Errf(413, "too_large", "Die Datei überschreitet die eingestellte Obergrenze.")
		}
		w, err := m.Write(id, p, c.Body(limit), WriteOpt{Size: c.R.ContentLength,
			Overwrite: c.Query("overwrite") == "1", User: c.User.Name, Reason: "upload"})
		if err == nil {
			c.Audit("files.upload", id+":"+p, map[string]any{"size": w.Size, "sha256": w.SHA256})
		}
		return w, err
	})
	s.Handle("POST "+prefix+"/save", httpx.Opt{Role: auth.Operator, Body: 8 << 20}, func(c *httpx.Ctx) (any, error) {
		var in struct {
			Root, Path, Content string
			SHA256              string // empty: create a new file
		}
		if err := c.JSON(&in); err != nil {
			return nil, err
		}
		if int64(len(in.Content)) > m.cfg.Limits.EditKB<<10 {
			return nil, httpx.Errf(413, "too_large", "Der Text ist für den Editor zu groß.")
		}
		w, err := m.Write(in.Root, in.Path, strings.NewReader(in.Content), WriteOpt{Size: int64(len(in.Content)),
			Overwrite: in.SHA256 != "", IfSHA256: in.SHA256, User: c.User.Name, Reason: "edit"})
		if err == nil {
			c.Audit("files.edit", in.Root+":"+in.Path, map[string]any{"sha256": w.SHA256, "previous": w.Version})
		}
		return w, err
	})
	s.Handle("POST "+prefix+"/mkdir", write, func(c *httpx.Ctx) (any, error) {
		var in struct{ Root, Path string }
		if err := c.JSON(&in); err != nil {
			return nil, err
		}
		if err := m.Mkdir(in.Root, in.Path); err != nil {
			return nil, err
		}
		c.Audit("files.mkdir", in.Root+":"+in.Path, nil)
		return ok, nil
	})
	s.Handle("POST "+prefix+"/rename", write, func(c *httpx.Ctx) (any, error) {
		var in struct{ Root, From, To string }
		if err := c.JSON(&in); err != nil {
			return nil, err
		}
		if err := m.Rename(in.Root, in.From, in.To); err != nil {
			return nil, err
		}
		c.Audit("files.rename", in.Root+":"+in.From+" -> "+in.To, nil)
		return ok, nil
	})
	s.Handle("POST "+prefix+"/delete", write, func(c *httpx.Ctx) (any, error) {
		var in struct {
			Root  string
			Paths []string
		}
		if err := c.JSON(&in); err != nil {
			return nil, err
		}
		if len(in.Paths) == 0 || len(in.Paths) > 500 {
			return nil, httpx.BadRequest("Bitte wähle 1 bis 500 Einträge aus.")
		}
		type result struct {
			Path  string `json:"path"`
			Error string `json:"error,omitempty"`
		}
		res := []result{}
		for _, p := range in.Paths {
			r := result{Path: p}
			if v, err := m.Delete(in.Root, p, c.User.Name); err != nil {
				r.Error = "Löschen fehlgeschlagen."
				var e *httpx.Error
				if errors.As(err, &e) {
					r.Error = e.Msg
				}
			} else {
				c.Audit("files.delete", in.Root+":"+p, map[string]any{"version": v})
			}
			res = append(res, r)
		}
		return map[string]any{"results": res}, nil
	})
	s.Handle("POST "+prefix+"/restore", write, func(c *httpx.Ctx) (any, error) {
		var in struct{ Root, Path, Version string }
		if err := c.JSON(&in); err != nil {
			return nil, err
		}
		w, err := m.Restore(in.Root, in.Path, in.Version, c.User.Name)
		if err == nil {
			c.Audit("files.restore", in.Root+":"+in.Path, map[string]any{"version": in.Version})
		}
		return w, err
	})
}

var ok = map[string]bool{"ok": true}

// rolling lets ServeContent write through the deadline-extending writer.
type rolling struct {
	http.ResponseWriter
	w io.Writer
}

func (r rolling) Write(p []byte) (int, error) { return r.w.Write(p) }

// aborted turns a failure after the response has started into a broken
// connection, so that the browser does not mistake it for a complete file.
func aborted(err error) error {
	if err != nil {
		panic(http.ErrAbortHandler)
	}
	return nil
}

const zipMaxFiles, zipMaxBytes = 10000, 2 << 30

func (m *Manager) zip(c *httpx.Ctx, id string, paths []string) error {
	if len(paths) == 0 || len(paths) > 500 {
		return httpx.BadRequest("Bitte wähle 1 bis 500 Einträge aus.")
	}
	r, _, _, err := m.open(id, ".", false)
	if err != nil {
		return err
	}
	defer r.Close()
	// Measure first: a limit has to be reported before the download starts.
	type item struct {
		path string
		st   fs.FileInfo
	}
	var items []item
	var total int64
	for _, p := range paths {
		r2, _, p, err := m.open(id, p, false)
		if err != nil {
			return err
		}
		r2.Close()
		err = fs.WalkDir(r.FS(), p, func(f string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.Type().IsRegular() {
				return nil
			}
			st, err := d.Info()
			if err != nil {
				return err
			}
			items, total = append(items, item{f, st}), total+st.Size()
			if len(items) > zipMaxFiles || total > zipMaxBytes {
				return httpx.Errf(413, "too_large", "Die Auswahl ist für ein ZIP-Archiv zu groß (höchstens 10.000 Dateien und 2 GB).")
			}
			return c.R.Context().Err()
		})
		if err != nil {
			return translate(err)
		}
	}
	name := "auswahl.zip"
	if len(paths) == 1 && paths[0] != "." && paths[0] != "" {
		name = path.Base(paths[0]) + ".zip"
	}
	c.Attachment(name, "application/zip")
	z := zip.NewWriter(c.Stream())
	z.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) { return flate.NewWriter(w, flate.BestSpeed) })
	for _, it := range items {
		f, st, err := openFile(r, it.path)
		if err != nil {
			return aborted(err)
		}
		h, err := zip.FileInfoHeader(st)
		if err == nil {
			h.Name, h.Method = it.path, zip.Deflate
			var w io.Writer
			if w, err = z.CreateHeader(h); err == nil {
				_, err = io.Copy(w, f)
			}
		}
		f.Close()
		if err != nil {
			return aborted(err)
		}
	}
	return aborted(z.Close())
}
