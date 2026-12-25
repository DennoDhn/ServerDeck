package diag

import (
	"context"
	"errors"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/DennoDhn/ServerDeck/internal/config"
	"github.com/DennoDhn/ServerDeck/internal/helper"
	"github.com/DennoDhn/ServerDeck/internal/httpx"
)

type Line struct {
	Time  *time.Time `json:"time"` // nil if the line carries no readable timestamp
	Proc  string     `json:"proc,omitempty"`
	Msg   string     `json:"msg"`
	Level string     `json:"level"` // error, warn, info: derived from the wording
	Raw   string     `json:"-"`
}

var (
	bsdRe  = regexp.MustCompile(`^([A-Z][a-z]{2} [ 0-9]\d \d\d:\d\d:\d\d) (?:<[^>]*> )?(\S+) (?:([^\s:\[]+)(?:\[\d+\])?: )?(.*)$`)
	rfcRe  = regexp.MustCompile(`^(?:<\d+>1? ?)?(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?(?:Z|[+-]\d\d:?\d\d)) (\S+) (\S+)(.*)$`)
	errRe  = regexp.MustCompile(`(?i)\b(error|errors|failed|failure|fatal|panic|critical|crit|emerg|alert|segfault|core dumped|denied|refused|exited on signal|fehler|i/o error)\b`)
	warnRe = regexp.MustCompile(`(?i)\b(warn|warning|warnung|timeout|timed out|retry|retrying|deprecated|invalid|unable|cannot|could not|not found|exceeded)\b`)
)

func level(s string) string {
	switch {
	case errRe.MatchString(s):
		return "error"
	case warnRe.MatchString(s):
		return "warn"
	}
	return "info"
}

func ParseLine(s string, now time.Time) Line {
	l := Line{Msg: s, Raw: s, Level: level(s)}
	if m := bsdRe.FindStringSubmatch(s); m != nil {
		if t, err := time.ParseInLocation("Jan _2 15:04:05", m[1], now.Location()); err == nil {
			t = time.Date(now.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, now.Location())
			if t.After(now.Add(24 * time.Hour)) { // the format has no year
				t = t.AddDate(-1, 0, 0)
			}
			l.Time, l.Proc, l.Msg = &t, m[3], m[4]
		}
	} else if m := rfcRe.FindStringSubmatch(s); m != nil {
		for _, f := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999Z0700"} {
			if t, err := time.Parse(f, m[1]); err == nil {
				l.Time, l.Proc, l.Msg = &t, m[3], strings.TrimSpace(m[4])
				break
			}
		}
	}
	return l
}

type Filter struct {
	Q     string
	Level string // minimum: "", warn, error
	Since time.Time
	Limit int
}

func (f Filter) match(l Line) bool {
	if f.Level == "error" && l.Level != "error" || f.Level == "warn" && l.Level == "info" {
		return false
	}
	if !f.Since.IsZero() && (l.Time == nil || l.Time.Before(f.Since)) {
		return false
	}
	return f.Q == "" || strings.Contains(strings.ToLower(l.Raw), strings.ToLower(f.Q))
}

// ReadLog returns the tail of a configured log. Files that only root may read
// are fetched through the helper, which needs the admin role.
func ReadLog(ctx context.Context, cfg *config.Config, id string, admin bool) (text string, viaHelper bool, err error) {
	l, ok := cfg.Log(id)
	if !ok {
		return "", false, httpx.NotFound("Dieses Protokoll ist nicht konfiguriert.")
	}
	b, err := helper.Tail(l.Path, helper.LogTail)
	switch {
	case err == nil:
		return strings.ToValidUTF8(string(b), "\uFFFD"), false, nil
	case errors.Is(err, os.ErrNotExist):
		return "", false, httpx.NotFound("Die Protokolldatei existiert (noch) nicht.")
	case !errors.Is(err, os.ErrPermission):
		return "", false, err
	case !admin:
		return "", true, httpx.Errf(403, "forbidden", "Dieses Protokoll dürfen nur Administratoren lesen.")
	}
	r, err := helper.Call(ctx, cfg.HelperSocket, helper.Request{Op: "log", Name: id})
	if err != nil {
		return "", true, httpx.Errf(503, "helper", "Das Protokoll ist nur für root lesbar, und der ServerDeck-Helper hat es nicht geliefert.")
	}
	return r.Output, true, nil
}

// Select parses and filters text; the newest lines come first.
func Select(text string, f Filter) (out []Line, truncated bool) {
	now := time.Now()
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	out = []Line{}
	for i := len(lines) - 1; i >= 0; i-- {
		if lines[i] == "" {
			continue
		}
		if l := ParseLine(lines[i], now); f.match(l) {
			if len(out) == f.Limit {
				return out, true
			}
			out = append(out, l)
		}
	}
	return out, false
}
