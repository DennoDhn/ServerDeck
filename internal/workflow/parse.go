// Package workflow turns instructions copied from an assistant into a
// checklist that a person works through by hand. Nothing here is ever executed.
package workflow

import (
	"cmp"
	"regexp"
	"strings"
	"time"

	"github.com/DennoDhn/ServerDeck/internal/fsutil"
)

type Output struct {
	Time time.Time `json:"time"`
	Kind string    `json:"kind"` // output, error
	Text string    `json:"text"`
}

type Step struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"` // command, file, task
	Title    string   `json:"title"`
	Text     string   `json:"text,omitempty"`
	Lang     string   `json:"lang,omitempty"`
	Code     string   `json:"code,omitempty"`
	Expected string   `json:"expected,omitempty"`
	Admin    []string `json:"admin,omitempty"` // why administrative rights are needed
	Risks    []string `json:"risks,omitempty"`
	Status   string   `json:"status"` // open, done, failed, skipped
	Note     string   `json:"note,omitempty"`
	Outputs  []Output `json:"outputs,omitempty"`
}

var (
	fenceRe  = regexp.MustCompile("^\\s*(`{3,}|~{3,})\\s*([A-Za-z0-9_+.-]*)")
	headRe   = regexp.MustCompile(`^#{1,6}\s+(.+?)\s*#*$`)
	numRe    = regexp.MustCompile(`^\s{0,3}(?:\*\*)?(?:(?:Schritt|Step)\s+)?\d{1,3}[.):]\s*(.+)$`)
	boxRe    = regexp.MustCompile(`^\s*[-*]\s+\[([ xX])\]\s+(.+)$`)
	promptRe = regexp.MustCompile(`^\s*(?:[\w.-]+@[\w.-]+[^$#%]*)?[$#%]\s+\S`)
	cmdRe    = regexp.MustCompile(`^\s*(?:sudo|doas|su|pkg|service|sysrc|cd|ls|cat|cp|mv|rm|mkdir|chmod|chown|echo|fetch|curl|git|make|tar|ps|top|df|du|mount|grep|find|sh|vi|ee|nano|ssh|scp|sysctl|kldload|gpart|freebsd-update|mysql|mariadb|pw|dmesg|tail|head)\b`)
)

var shellLangs = map[string]bool{"": true, "sh": true, "bash": true, "shell": true, "zsh": true, "csh": true, "tcsh": true, "console": true, "terminal": true, "shell-session": true}
var outputLangs = map[string]bool{"text": true, "txt": true, "output": true, "log": true, "plaintext": true}

type pattern struct {
	re  *regexp.Regexp
	msg string
}

var adminPatterns = []pattern{
	{regexp.MustCompile(`(?m)(^|[;&|]\s*|\s)(sudo|doas)\s`), "nutzt sudo oder doas"},
	{regexp.MustCompile(`(?m)^\s*su(\s+-|\s*$|\s+root)`), "wechselt zu root"},
	{regexp.MustCompile(`(?m)^\s*(?:[\w.-]+@[\w.-]+[^$#%\n]*)?#\s+(?:pkg|service|sysrc|kld\w+|gpart|pw|mount|freebsd-update|reboot|shutdown|chown)\b`), "ist als root-Eingabe (#) geschrieben"},
	{regexp.MustCompile(`(?m)(^|[;&|]\s*)\s*(pkg\s+(install|delete|remove|upgrade|update|autoremove|add|bootstrap)|service\s+\S+\s+\w+|sysrc\s|kld(un)?load|gpart\s|newfs|mount\s|umount\s|pw\s+(user|group)|adduser|rmuser|freebsd-update\s|reboot|shutdown|passwd\s+\w)`), "verändert das System"},
	{regexp.MustCompile(`(?:>>?|\b(?:tee|vi|ee|nano|cp|mv|rm|chmod|chown|install)\b[^\n]*)\s*(?:/etc/|/boot/|/usr/local/etc/|/var/db/)`), "schreibt in Systemverzeichnisse"},
}

var riskPatterns = []pattern{
	{regexp.MustCompile(`\brm\s+(-\w*[rRf]\w*\s+)+`), "Löscht Dateien ohne Rückfrage."},
	{regexp.MustCompile(`\brm\s+(-\w+\s+)*(/|/\*|~|\$HOME|/usr|/etc|/var|/boot|/home)/?\s*($|[;&|\n])`), "Löscht ein zentrales Verzeichnis. Nicht ausführen, ohne den Zweck sicher zu kennen."},
	{regexp.MustCompile(`\b(dd\s+[^\n]*of=|newfs(_\w+)?\s|gpart\s+(destroy|delete|create|bootcode|modify)|zpool\s+(destroy|labelclear)|geli\s+init|fdisk\s|bsdlabel\s+-[wB])`), "Kann Datenträger oder Partitionen überschreiben."},
	{regexp.MustCompile(`\b(curl|fetch|wget)\b[^\n|]*\|\s*(sudo\s+|doas\s+)?(ba|z|c|tc)?sh\b`), "Führt ungeprüften Code direkt aus dem Internet aus."},
	{regexp.MustCompile(`sshd_config|\b(service|onerestart)\s+sshd\b|authorized_keys`), "Betrifft den SSH-Zugang. Halte eine zweite Sitzung offen."},
	{regexp.MustCompile(`/boot/|loader\.conf|\bkldload\b`), "Betrifft den Systemstart oder den Kernel."},
	{regexp.MustCompile(`\b(ipfw|pfctl)\b|pf\.conf|firewall_enable|\bifconfig\s+\S+\s+(down|delete|inet)|service\s+(netif|routing|pf|ipfw)`), "Betrifft Netzwerk oder Firewall und kann die Verbindung trennen."},
	{regexp.MustCompile(`(?m)(^|[;&|]\s*|sudo\s+|doas\s+)\s*(reboot|shutdown|halt|poweroff|init\s+[06])\b`), "Startet den Server neu oder schaltet ihn ab."},
	{regexp.MustCompile(`chmod\s+(-R\s+)?0?777\b`), "Gibt allen Benutzern Schreibrechte."},
	{regexp.MustCompile(`(?i)\b(drop\s+(database|table)|truncate\s+table)\b`), "Löscht Datenbankinhalte."},
	{regexp.MustCompile(`\bfreebsd-update\b[^\n]*\bupgrade\b|\bpkg\s+(autoremove|upgrade)\b`), "Ändert viele Pakete oder das Grundsystem. Vorher sichern."},
}

func scan(ps []pattern, s string) []string {
	var out []string
	for _, p := range ps {
		if p.re.MatchString(s) {
			out = append(out, p.msg)
		}
	}
	return out
}

// annotate derives everything that depends on the step's code.
func (s *Step) annotate() {
	s.Admin, s.Risks = nil, nil
	if s.Kind == "command" {
		s.Admin, s.Risks = scan(adminPatterns, s.Code), scan(riskPatterns, s.Code)
	}
}

func clean(s string) string {
	return strings.TrimRight(strings.ReplaceAll(strings.Trim(strings.TrimSpace(s), "*"), "`", ""), ": ")
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// Parse splits Markdown-like text into steps. Code blocks become commands or
// file contents, numbered items and checkboxes without code become tasks.
func Parse(src string) []Step {
	src = strings.ReplaceAll(strings.ReplaceAll(src, "\r\n", "\n"), "\r", "\n")
	steps := []Step{}
	title, prose := "", []string{}
	pending := false // a numbered title that has produced no step yet
	add := func(s Step) {
		s.ID, s.Status = fsutil.RandHex(4), cmp.Or(s.Status, "open")
		s.Text = strings.TrimSpace(s.Text)
		if s.Title == "" {
			first, _, _ := strings.Cut(strings.TrimSpace(s.Code+"\n"+s.Text), "\n")
			s.Title = first
		}
		s.Title = cut(clean(s.Title), 160)
		s.annotate()
		steps = append(steps, s)
	}
	flush := func() {
		if pending {
			add(Step{Kind: "task", Title: title, Text: strings.Join(prose, "\n")})
			title = ""
		}
		prose, pending = nil, false
	}
	lines := strings.Split(src, "\n")
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		if m := fenceRe.FindStringSubmatch(l); m != nil {
			fence, lang := m[1], strings.ToLower(m[2])
			var code []string
			for i++; i < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[i]), fence); i++ {
				code = append(code, lines[i])
			}
			body := strings.Trim(dedent(code), "\n")
			if strings.TrimSpace(body) == "" {
				continue
			}
			if n := len(steps); outputLangs[lang] && n > 0 && !pending {
				steps[n-1].Expected = strings.TrimSpace(steps[n-1].Expected + "\n" + body)
				prose = nil
				continue
			}
			k := "command"
			if !shellLangs[lang] {
				k = "file"
			}
			add(Step{Kind: k, Title: title, Text: strings.Join(prose, "\n"), Lang: lang, Code: body})
			prose, pending = nil, false
			continue
		}
		if m := boxRe.FindStringSubmatch(l); m != nil {
			flush()
			st := "open"
			if m[1] != " " {
				st = "done"
			}
			add(Step{Kind: "task", Title: m[2], Status: st})
			continue
		}
		if m := numRe.FindStringSubmatch(l); m != nil {
			flush()
			title, pending = m[1], true
			continue
		}
		if m := headRe.FindStringSubmatch(l); m != nil {
			flush()
			title = m[1]
			if n := numRe.FindStringSubmatch(title); n != nil {
				title, pending = n[1], true
			}
			continue
		}
		if strings.TrimSpace(l) != "" || len(prose) > 0 {
			prose = append(prose, l)
		}
	}
	if len(steps) == 0 && !pending {
		if t := strings.TrimSpace(src); t != "" {
			if first, _, _ := strings.Cut(t, "\n"); cmdRe.MatchString(first) || promptRe.MatchString(first) {
				add(Step{Kind: "command", Lang: "sh", Code: t})
			} else {
				add(Step{Kind: "task", Text: t})
			}
		}
		return steps
	}
	flush()
	return steps
}

func dedent(lines []string) string {
	ind := -1
	for _, l := range lines {
		if t := strings.TrimLeft(l, " "); t != "" && (ind < 0 || len(l)-len(t) < ind) {
			ind = len(l) - len(t)
		}
	}
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = strings.TrimRight(l[min(max(ind, 0), len(l)):], " ")
	}
	return strings.Join(out, "\n")
}
