package diag

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/DennoDhn/ServerDeck/internal/auth"
	"github.com/DennoDhn/ServerDeck/internal/config"
	"github.com/DennoDhn/ServerDeck/internal/eventlog"
	"github.com/DennoDhn/ServerDeck/internal/httpx"
	"github.com/DennoDhn/ServerDeck/internal/sysinfo"
)

type ServiceState struct {
	Name  string `json:"name"`
	State string `json:"state"`
}

type Module struct {
	Cfg      *config.Config
	Log      *eventlog.Log
	Info     *sysinfo.Collector
	Version  string
	Services func(context.Context) []ServiceState
}

func filterOf(c *httpx.Ctx) (Filter, error) {
	f := Filter{Q: strings.TrimSpace(c.Query("q")), Level: c.Query("level"), Limit: 300}
	if f.Level != "" && f.Level != "warn" && f.Level != "error" {
		return f, httpx.BadRequest("Unbekannte Stufe.")
	}
	if len(f.Q) > 200 {
		return f, httpx.BadRequest("Der Suchbegriff ist zu lang.")
	}
	if h := c.Query("hours"); h != "" {
		n, err := strconv.Atoi(h)
		if err != nil || n < 1 || n > 24*366 {
			return f, httpx.BadRequest("Ungültiger Zeitraum.")
		}
		f.Since = time.Now().Add(-time.Duration(n) * time.Hour)
	}
	return f, nil
}

func (m *Module) events(f Filter) ([]eventlog.Event, error) {
	return m.Log.Read(f.Limit, func(e *eventlog.Event) bool {
		b, _ := json.Marshal(e)
		t := e.Time
		return f.match(Line{Time: &t, Level: e.Level, Raw: string(b)})
	})
}

func (m *Module) Routes(s *httpx.Server, prefix string) {
	s.Handle("GET "+prefix+"/sources", httpx.Opt{Role: auth.Viewer}, func(c *httpx.Ctx) (any, error) {
		type src struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		out := []src{}
		if c.User.Role.Allows(auth.Admin) {
			out = append(out, src{"serverdeck", "ServerDeck"})
		}
		for _, l := range m.Cfg.Logs {
			out = append(out, src{l.ID, l.Name})
		}
		return map[string]any{"sources": out}, nil
	})
	s.Handle("GET "+prefix+"/log/{id}", httpx.Opt{Role: auth.Operator}, func(c *httpx.Ctx) (any, error) {
		f, err := filterOf(c)
		if err != nil {
			return nil, err
		}
		text, _, err := ReadLog(c.R.Context(), m.Cfg, c.R.PathValue("id"), c.User.Role.Allows(auth.Admin))
		if err != nil {
			return nil, err
		}
		l, more := Select(text, f)
		for i := range l {
			l[i].Msg = Redact(l[i].Msg)
		}
		return map[string]any{"lines": l, "truncated": more, "tail_bytes": len(text)}, nil
	})
	s.Handle("GET "+prefix+"/events", httpx.Opt{Role: auth.Admin}, func(c *httpx.Ctx) (any, error) {
		f, err := filterOf(c)
		if err != nil {
			return nil, err
		}
		e, err := m.events(f)
		return map[string]any{"events": e}, err
	})
	s.Handle("GET "+prefix+"/export/{id}", httpx.Opt{Role: auth.Operator}, m.export)
	s.Handle("GET "+prefix+"/report", httpx.Opt{Role: auth.Admin}, m.report)
}

// export delivers one filtered log as TXT, JSON or CSV.
func (m *Module) export(c *httpx.Ctx) (any, error) {
	f, err := filterOf(c)
	if err != nil {
		return nil, err
	}
	f.Limit = 10000
	id := c.R.PathValue("id")
	var rows []Line
	if id == "serverdeck" {
		if !c.User.Role.Allows(auth.Admin) {
			return nil, httpx.Errf(403, "forbidden", "Dafür fehlt deinem Konto die Berechtigung.")
		}
		ev, err := m.events(f)
		if err != nil {
			return nil, err
		}
		for _, e := range ev {
			b := eventLine(e, masker(c.Query("anon") == "1"))
			t := e.Time
			rows = append(rows, Line{Time: &t, Proc: e.Kind + "/" + e.Action, Level: e.Level, Msg: b, Raw: b})
		}
	} else {
		text, _, err := ReadLog(c.R.Context(), m.Cfg, id, c.User.Role.Allows(auth.Admin))
		if err != nil {
			return nil, err
		}
		rows, _ = Select(text, f)
	}
	mask := masker(c.Query("anon") == "1")
	for i := range rows {
		rows[i].Msg, rows[i].Raw = mask(rows[i].Msg), mask(rows[i].Raw)
	}
	var b bytes.Buffer
	ctype := "text/plain; charset=utf-8"
	format := c.Query("format")
	switch format {
	case "txt":
		fmt.Fprintf(&b, "ServerDeck-Protokollauszug\nQuelle: %s\nErstellt: %s\nEinträge: %d (neueste zuerst)\nHinweis: Zugangsdaten wurden automatisch maskiert.\n\n",
			id, time.Now().Format(time.RFC3339), len(rows))
		for _, l := range rows {
			b.WriteString(l.Raw + "\n")
		}
	case "json":
		ctype = "application/json"
		e := json.NewEncoder(&b)
		e.SetIndent("", " ")
		if err := e.Encode(map[string]any{"format": "serverdeck.log/1", "source": id, "created": time.Now().UTC(), "redacted": true, "lines": rows}); err != nil {
			return nil, err
		}
	case "csv":
		ctype = "text/csv; charset=utf-8"
		w := csv.NewWriter(&b)
		_ = w.Write([]string{"zeit", "stufe", "prozess", "meldung"})
		for _, l := range rows {
			t := ""
			if l.Time != nil {
				t = l.Time.Format(time.RFC3339)
			}
			_ = w.Write([]string{t, l.Level, csvSafe(l.Proc), csvSafe(l.Msg)})
		}
		w.Flush()
	default:
		return nil, httpx.BadRequest("Unbekanntes Format.")
	}
	c.Audit("diag.export", id, map[string]any{"format": format, "rows": len(rows)})
	c.Attachment(fmt.Sprintf("%s-%s.%s", id, time.Now().Format("20060102-1504"), format), ctype)
	_, _ = c.Stream().Write(b.Bytes())
	return nil, nil
}

// eventLine renders one event as a single masked JSON line.
func eventLine(e eventlog.Event, mask func(string) string) string {
	b, err := RedactJSON(e, mask)
	var one bytes.Buffer
	if err != nil || json.Compact(&one, b) != nil {
		return ""
	}
	return one.String()
}

// csvSafe stops spreadsheets from treating log text as a formula.
func csvSafe(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

func masker(anon bool) func(string) string {
	if anon {
		return func(s string) string { return RedactNetwork(Redact(s)) }
	}
	return Redact
}

func mib(b uint64) string { return fmt.Sprintf("%.0f MiB", float64(b)/(1<<20)) }

// report bundles everything an external assistant needs into one ZIP.
func (m *Module) report(c *httpx.Ctx) (any, error) {
	anon := c.Query("anon") == "1"
	mask := masker(anon)
	ctx := c.R.Context()
	c.Extend(3 * time.Minute)
	st, live := *m.Info.Static(), *m.Info.Live()
	if anon {
		st.Hostname = "[HOST]"
	}
	procs, perr := m.Info.Procs(ctx)
	svcs := m.Services(ctx)

	var md strings.Builder
	na := func(s string) string {
		if s == "" {
			return "nicht verfügbar"
		}
		return s
	}
	fmt.Fprintf(&md, "# ServerDeck-Diagnosebericht\n\n- Format: serverdeck.report/1\n- Erstellt: %s\n- ServerDeck: %s\n- Zugangsdaten: automatisch maskiert (%s)\n- Netzwerkadressen: %s\n\n",
		time.Now().Format(time.RFC3339), m.Version, Mask, map[bool]string{true: "maskiert", false: "enthalten"}[anon])
	md.WriteString("> Die Maskierung arbeitet mit Mustern und kann Lücken haben. Bitte vor der Weitergabe durchsehen.\n\n")
	fmt.Fprintf(&md, "## System\n\n| Merkmal | Wert |\n|---|---|\n| System | %s %s (%s) |\n| Userland | %s |\n| Hostname | %s |\n| CPU | %s, %d Threads |\n",
		st.OS, st.OSVersion, st.Arch, na(st.Userland), st.Hostname, na(st.CPUModel), st.CPUs)
	if live.Uptime != nil {
		fmt.Fprintf(&md, "| Betriebszeit | %s |\n", (time.Duration(*live.Uptime) * time.Second).String())
	}
	if live.CPUPercent != nil {
		fmt.Fprintf(&md, "| CPU-Auslastung | %.0f %% |\n", *live.CPUPercent)
	}
	if len(live.Load) == 3 {
		fmt.Fprintf(&md, "| Load | %.2f %.2f %.2f |\n", live.Load[0], live.Load[1], live.Load[2])
	}
	if x := live.Memory; x != nil {
		fmt.Fprintf(&md, "| RAM | %s von %s belegt |\n| Swap | %s von %s belegt |\n", mib(x.Used), mib(x.Total), mib(x.SwapUsed), mib(x.SwapSize))
	}
	md.WriteString("\n## Dateisysteme\n\n| Mount | Typ | Belegt | Frei |\n|---|---|---|---|\n")
	for _, f := range live.FS {
		fmt.Fprintf(&md, "| %s | %s | %s | %s |\n", f.Mount, f.Type, mib(f.Used), mib(f.Avail))
	}
	md.WriteString("\n## Dienste\n\n| Dienst | Status |\n|---|---|\n")
	for _, s := range svcs {
		fmt.Fprintf(&md, "| %s | %s |\n", s.Name, s.State)
	}
	missing := map[string]string{}
	for k, v := range st.Missing {
		missing[k] = v
	}
	for k, v := range live.Missing {
		missing[k] = v
	}

	files := map[string][]byte{}
	order := []string{"bericht.md", "bericht.json", "prozesse.csv"}
	md.WriteString("\n## Auffällige Protokollzeilen (neueste zuerst, höchstens 25 je Quelle)\n")
	admin := c.User.Role.Allows(auth.Admin)
	for _, l := range m.Cfg.Logs {
		text, _, err := ReadLog(ctx, m.Cfg, l.ID, admin)
		if err != nil {
			missing["log:"+l.ID] = "nicht lesbar"
			continue
		}
		text = mask(text)
		n := "protokolle/" + l.ID + ".txt"
		files[n], order = []byte(text), append(order, n)
		hits, _ := Select(text, Filter{Level: "warn", Limit: 25})
		fmt.Fprintf(&md, "\n### %s (`%s`)\n\n", l.Name, l.Path)
		if len(hits) == 0 {
			md.WriteString("Keine auffälligen Zeilen im gelesenen Ausschnitt.\n")
			continue
		}
		md.WriteString("```text\n")
		for _, h := range hits {
			md.WriteString(strings.ReplaceAll(h.Raw, "```", "'''") + "\n")
		}
		md.WriteString("```\n")
	}
	ev, err := m.Log.Read(1000, nil)
	if err != nil {
		return nil, err
	}
	var evb bytes.Buffer
	for _, e := range ev {
		evb.WriteString(eventLine(e, mask) + "\n")
	}
	files["protokolle/serverdeck.jsonl"], order = evb.Bytes(), append(order, "protokolle/serverdeck.jsonl")
	if len(missing) > 0 {
		md.WriteString("\n## Nicht verfügbar\n\n")
		for k, v := range missing {
			fmt.Fprintf(&md, "- %s: %s\n", k, v)
		}
	}
	var pb bytes.Buffer
	w := csv.NewWriter(&pb)
	_ = w.Write([]string{"pid", "benutzer", "cpu_prozent", "rss_bytes", "laufzeit_s", "status", "name"})
	for _, p := range procs {
		_ = w.Write([]string{strconv.Itoa(p.PID), p.User, fmt.Sprint(p.CPU), fmt.Sprint(p.RSS), fmt.Sprint(p.Elapsed), p.State, csvSafe(p.Name)})
	}
	w.Flush()
	js, err := RedactJSON(map[string]any{"format": "serverdeck.report/1", "created": time.Now().UTC(),
		"serverdeck_version": m.Version, "redacted": true, "network_redacted": anon, "system": st, "live": live,
		"services": svcs, "missing": missing}, mask)
	if err = errors.Join(err, perr); err != nil {
		return nil, err
	}
	files["bericht.md"], files["bericht.json"], files["prozesse.csv"] = []byte(mask(md.String())), js, pb.Bytes()

	c.Audit("diag.report", "", map[string]any{"anonymised": anon})
	c.Attachment("serverdeck-diagnose-"+time.Now().Format("20060102-1504")+".zip", "application/zip")
	z := zip.NewWriter(c.Stream())
	for _, n := range order {
		h := &zip.FileHeader{Name: n, Method: zip.Deflate, Modified: time.Now()}
		if f, err := z.CreateHeader(h); err == nil {
			_, _ = f.Write(files[n])
		}
	}
	_ = z.Close()
	return nil, nil
}
