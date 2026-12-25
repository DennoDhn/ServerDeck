package backup

import (
	"errors"
	"net/http"
	"os"
	"time"

	"github.com/DennoDhn/ServerDeck/internal/auth"
	"github.com/DennoDhn/ServerDeck/internal/fsutil"
	"github.com/DennoDhn/ServerDeck/internal/httpx"
)

func (m *Manager) Routes(s *httpx.Server, prefix string) {
	op := httpx.Opt{Role: auth.Operator}
	danger := httpx.Opt{Role: auth.Admin, Confirm: true, Body: 8 << 20}
	s.Handle("GET "+prefix+"/list", httpx.Opt{Role: auth.Viewer}, func(*httpx.Ctx) (any, error) {
		type set struct {
			ID    string   `json:"id"`
			Name  string   `json:"name"`
			Paths []string `json:"paths,omitempty"`
		}
		sets := []set{{ID: StateSet, Name: "ServerDeck-Konfiguration und -Daten"}}
		for _, b := range m.Cfg.Backup.Sets {
			sets = append(sets, set{b.ID, b.Name, b.Paths})
		}
		l, err := m.List()
		if err != nil {
			return nil, err
		}
		var used int64
		for _, i := range l {
			used += i.Archive
		}
		sp, _ := fsutil.DiskSpace(m.Dir)
		res := map[string]any{"sets": sets, "backups": l, "used": used, "space": sp, "keep": m.Cfg.Backup.Keep,
			"max_total": m.Cfg.Backup.MaxTotalMB << 20, "schedule": m.Cfg.Backup.Schedule}
		if m.Cfg.Backup.Schedule.Enabled {
			res["next"] = Next(time.Now(), m.Cfg.Backup.Schedule.Time)
		}
		return res, nil
	})
	s.Handle("POST "+prefix+"/create", op, func(c *httpx.Ctx) (any, error) {
		var in struct{ Set string }
		if err := c.JSON(&in); err != nil {
			return nil, err
		}
		c.Extend(30 * time.Minute)
		i, err := m.Create(c.R.Context(), in.Set, "manual", false)
		if err == nil {
			c.Audit("backup.create", i.ID, map[string]any{"files": i.Files, "archive": i.Archive})
		}
		return i, err
	})
	s.Handle("POST "+prefix+"/{id}/verify", op, func(c *httpx.Ctx) (any, error) {
		c.Extend(30 * time.Minute)
		return m.Verify(c.R.Context(), c.R.PathValue("id"))
	})
	s.Handle("GET "+prefix+"/{id}/preview", op, func(c *httpx.Ctx) (any, error) {
		c.Extend(30 * time.Minute)
		l, err := m.Preview(c.R.Context(), c.R.PathValue("id"))
		return map[string]any{"files": l}, err
	})
	s.Handle("GET "+prefix+"/{id}/download", op, func(c *httpx.Ctx) (any, error) {
		i, err := m.Get(c.R.PathValue("id"))
		if err != nil {
			return nil, err
		}
		if i.Set == StateSet {
			return nil, httpx.Errf(403, "cli_only", "Diese Sicherung enthält Kontodaten und bleibt deshalb auf dem Server.")
		}
		f, err := os.Open(m.archive(i.ID))
		if errors.Is(err, os.ErrNotExist) {
			return nil, errNoBackup
		}
		if err != nil {
			return nil, err
		}
		defer f.Close()
		c.Audit("backup.download", i.ID, nil)
		c.Extend(time.Hour)
		c.Attachment(i.ID+".tar.gz", "application/gzip")
		http.ServeContent(c.W, c.R, "", i.Created, f)
		return nil, nil
	})
	s.Handle("POST "+prefix+"/{id}/restore", danger, func(c *httpx.Ctx) (any, error) {
		var in struct{ Paths []string }
		if err := c.JSON(&in); err != nil {
			return nil, err
		}
		if len(in.Paths) == 0 {
			return nil, httpx.BadRequest("Bitte wähle mindestens eine Datei aus.")
		}
		c.Extend(30 * time.Minute)
		l, err := m.Restore(c.R.Context(), c.R.PathValue("id"), in.Paths, c.User.Name)
		c.Audit("backup.restore", c.R.PathValue("id"), map[string]any{"files": len(l)})
		return map[string]any{"files": l}, err
	})
	s.Handle("DELETE "+prefix+"/{id}", danger, func(c *httpx.Ctx) (any, error) {
		if err := m.Delete(c.R.PathValue("id")); err != nil {
			return nil, err
		}
		c.Audit("backup.delete", c.R.PathValue("id"), nil)
		return map[string]bool{"ok": true}, nil
	})
}
