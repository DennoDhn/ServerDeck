package workflow

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/DennoDhn/ServerDeck/internal/auth"
	"github.com/DennoDhn/ServerDeck/internal/diag"
	"github.com/DennoDhn/ServerDeck/internal/fsutil"
	"github.com/DennoDhn/ServerDeck/internal/httpx"
)

type Workflow struct {
	ID      string    `json:"id"`
	Title   string    `json:"title"`
	Source  string    `json:"source"`
	Created time.Time `json:"created"`
	Updated time.Time `json:"updated"`
	By      string    `json:"by"`
	Rev     int       `json:"rev"`
	Steps   []Step    `json:"steps"`
}

type Summary struct {
	ID      string    `json:"id"`
	Title   string    `json:"title"`
	Updated time.Time `json:"updated"`
	Steps   int       `json:"steps"`
	Closed  int       `json:"closed"`
	Failed  int       `json:"failed"`
}

type Module struct {
	Dir string
	mu  sync.Mutex
}

const (
	maxDoc   = 1 << 20
	maxDocs  = 200
	maxSteps = 300
)

var (
	idRe     = regexp.MustCompile(`^[0-9a-f]{16}$`)
	statuses = []string{"open", "done", "failed", "skipped"}
	errGone  = httpx.NotFound("Diesen Ablauf gibt es nicht (mehr).")
)

func (m *Module) load(id string) (*Workflow, error) {
	if !idRe.MatchString(id) {
		return nil, errGone
	}
	b, err := os.ReadFile(filepath.Join(m.Dir, id+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, errGone
	}
	if err != nil {
		return nil, err
	}
	w := &Workflow{}
	return w, json.Unmarshal(b, w)
}

func (m *Module) list() ([]Summary, error) {
	fs, err := filepath.Glob(filepath.Join(m.Dir, "*.json"))
	out := []Summary{}
	for _, f := range fs {
		w, err := m.load(strings.TrimSuffix(filepath.Base(f), ".json"))
		if err != nil {
			continue
		}
		s := Summary{ID: w.ID, Title: w.Title, Updated: w.Updated, Steps: len(w.Steps)}
		for _, x := range w.Steps {
			switch x.Status {
			case "done", "skipped":
				s.Closed++
			case "failed":
				s.Failed++
			}
		}
		out = append(out, s)
	}
	slices.SortFunc(out, func(a, b Summary) int { return cmp.Compare(b.Updated.Unix(), a.Updated.Unix()) })
	return out, err
}

func (w *Workflow) validate() error {
	w.Title = strings.TrimSpace(w.Title)
	if w.Title == "" || len(w.Title) > 300 {
		return httpx.BadRequest("Bitte gib einen Titel mit höchstens 300 Zeichen an.")
	}
	if len(w.Steps) > maxSteps {
		return httpx.BadRequest("Ein Ablauf darf höchstens 300 Schritte haben.")
	}
	ids := map[string]bool{}
	for i := range w.Steps {
		s := &w.Steps[i]
		if s.ID == "" || len(s.ID) > 32 || ids[s.ID] || !slices.Contains(statuses, s.Status) ||
			!slices.Contains([]string{"command", "file", "task"}, s.Kind) {
			return httpx.BadRequest("Ein Schritt ist ungültig.")
		}
		ids[s.ID] = true
		s.annotate() // warnings always come from the server, never from the client
		for _, o := range s.Outputs {
			if o.Kind != "output" && o.Kind != "error" {
				return httpx.BadRequest("Eine Ausgabe ist ungültig.")
			}
		}
	}
	return nil
}

func (m *Module) Routes(s *httpx.Server, prefix string) {
	read := httpx.Opt{Role: auth.Viewer}
	write := httpx.Opt{Role: auth.Operator, Body: maxDoc}
	s.Handle("GET "+prefix+"/items", read, func(*httpx.Ctx) (any, error) {
		l, err := m.list()
		return map[string]any{"items": l}, err
	})
	s.Handle("GET "+prefix+"/items/{id}", read, func(c *httpx.Ctx) (any, error) { return m.load(c.R.PathValue("id")) })
	s.Handle("POST "+prefix+"/parse", write, func(c *httpx.Ctx) (any, error) {
		var in struct{ Source string }
		if err := c.JSON(&in); err != nil {
			return nil, err
		}
		st := Parse(in.Source)
		if len(st) > maxSteps {
			return nil, httpx.BadRequest("Der Text ergibt mehr als 300 Schritte. Teile ihn auf.")
		}
		return map[string]any{"steps": st}, nil
	})
	s.Handle("POST "+prefix+"/items", write, func(c *httpx.Ctx) (any, error) {
		var in struct{ Title, Source string }
		if err := c.JSON(&in); err != nil {
			return nil, err
		}
		now := time.Now().UTC()
		w := &Workflow{ID: fsutil.RandHex(8), Title: in.Title, Source: in.Source, Created: now, Updated: now, By: c.User.Name, Rev: 1, Steps: Parse(in.Source)}
		if err := w.validate(); err != nil {
			return nil, err
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		if l, _ := m.list(); len(l) >= maxDocs {
			return nil, httpx.Conflict("limit", "Es sind bereits 200 Abläufe gespeichert. Lösche zuerst nicht mehr benötigte.")
		}
		return w, fsutil.WriteJSON(filepath.Join(m.Dir, w.ID+".json"), w, 0o600)
	})
	s.Handle("PUT "+prefix+"/items/{id}", write, func(c *httpx.Ctx) (any, error) {
		var in struct {
			Title string
			Rev   int
			Steps []Step
		}
		if err := c.JSON(&in); err != nil {
			return nil, err
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		w, err := m.load(c.R.PathValue("id"))
		if err != nil {
			return nil, err
		}
		if w.Rev != in.Rev {
			return nil, httpx.Conflict("changed", "Der Ablauf wurde in einem anderen Fenster geändert. Lade ihn neu.")
		}
		w.Title, w.Steps, w.Updated = in.Title, in.Steps, time.Now().UTC()
		w.Rev++
		if err := w.validate(); err != nil {
			return nil, err
		}
		return w, fsutil.WriteJSON(filepath.Join(m.Dir, w.ID+".json"), w, 0o600)
	})
	s.Handle("DELETE "+prefix+"/items/{id}", write, func(c *httpx.Ctx) (any, error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		w, err := m.load(c.R.PathValue("id"))
		if err != nil {
			return nil, err
		}
		c.Audit("workflow.delete", w.Title, nil)
		return map[string]bool{"ok": true}, os.Remove(filepath.Join(m.Dir, w.ID+".json"))
	})
	s.Handle("GET "+prefix+"/items/{id}/export", read, func(c *httpx.Ctx) (any, error) {
		w, err := m.load(c.R.PathValue("id"))
		if err != nil {
			return nil, err
		}
		var body, ctype string
		format := c.Query("format")
		switch format {
		case "md", "txt":
			body, ctype = diag.Redact(w.Markdown()), "text/plain; charset=utf-8"
		case "json":
			b, err := diag.RedactJSON(map[string]any{"format": "serverdeck.workflow/1", "redacted": true, "workflow": w}, diag.Redact)
			if err != nil {
				return nil, err
			}
			body, ctype = string(b), "application/json"
		default:
			return nil, httpx.BadRequest("Unbekanntes Format.")
		}
		c.Attachment("ablauf-"+w.Updated.Format("20060102")+"-"+w.ID[:6]+"."+format, ctype)
		_, _ = c.Stream().Write([]byte(body))
		return nil, nil
	})
}

var statusText = map[string]string{"open": "offen", "done": "erledigt", "failed": "fehlgeschlagen", "skipped": "übersprungen"}

// Markdown renders the full protocol for people and assistants alike.
func (w *Workflow) Markdown() string {
	var b strings.Builder
	fence := func(lang, s string) {
		f := "```"
		for strings.Contains(s, f) {
			f += "`"
		}
		fmt.Fprintf(&b, "\n%s%s\n%s\n%s\n", f, lang, s, f)
	}
	fmt.Fprintf(&b, "# Arbeitsprotokoll: %s\n\n- Erstellt: %s von %s\n- Stand: %s\n- Hinweis: Die Schritte wurden manuell ausgeführt. Zugangsdaten sind automatisch maskiert.\n",
		w.Title, w.Created.Format(time.RFC3339), w.By, w.Updated.Format(time.RFC3339))
	for i, s := range w.Steps {
		fmt.Fprintf(&b, "\n## %d. %s\n\nStatus: %s\n", i+1, s.Title, statusText[s.Status])
		if len(s.Admin) > 0 {
			fmt.Fprintf(&b, "Administrative Rechte: %s\n", strings.Join(s.Admin, ", "))
		}
		for _, r := range s.Risks {
			fmt.Fprintf(&b, "Achtung: %s\n", r)
		}
		if s.Text != "" {
			fmt.Fprintf(&b, "\n%s\n", s.Text)
		}
		if s.Code != "" {
			fence(s.Lang, s.Code)
		}
		if s.Expected != "" {
			b.WriteString("\nErwartet:\n")
			fence("text", s.Expected)
		}
		for _, o := range s.Outputs {
			fmt.Fprintf(&b, "\n%s (%s):\n", map[string]string{"output": "Ausgabe", "error": "Fehlermeldung"}[o.Kind], o.Time.Format(time.RFC3339))
			fence("text", o.Text)
		}
		if s.Note != "" {
			fmt.Fprintf(&b, "\nNotiz: %s\n", s.Note)
		}
	}
	return b.String()
}
