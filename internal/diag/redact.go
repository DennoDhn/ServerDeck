// Package diag reads logs, builds diagnostic reports and removes secrets from
// everything that leaves the server as an export.
package diag

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
)

const Mask = "[ENTFERNT]"

type rule struct {
	re   *regexp.Regexp
	repl string
}

var rules = []rule{
	{regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY( BLOCK)?-----.*?(-----END [A-Z0-9 ]*PRIVATE KEY( BLOCK)?-----|\z)`), "[PRIVATER SCHLÜSSEL ENTFERNT]"},
	// user:password@ in URLs
	{regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://[^\s:/@]*):[^\s/@]+@`), "${1}:" + Mask + "@"},
	{regexp.MustCompile(`(?i)\b(authorization|proxy-authorization|cookie|set-cookie|x-api-key|x-csrf-token)(["']?\s*[:=]\s*["']?)[^\r\n"']+`), "${1}${2}" + Mask},
	{regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/=-]{8,}`), "${1} " + Mask},
	// key = value, "key": "value", --password value, MYSQL_PASSWORD=value
	{regexp.MustCompile(`(?i)((?:[a-z0-9]+[_-])*(?:password|passwort|kennwort|passwd|passphrase|pwd|pw|secret|token|api[_-]?key|access[_-]?key|private[_-]?key|client[_-]?secret|psk|credentials?)(?:[_-][a-z0-9]+)*["']?\s*(?:[:=]|=>)\s*)("[^"\r\n]*"|'[^'\r\n]*'|[^\s,;&"']+)`), "${1}" + Mask},
	{regexp.MustCompile(`(?i)(--?(?:password|passwd|passphrase|secret|token|api-?key)\s+)("[^"\r\n]*"|'[^'\r\n]*'|[^\s-][^\s]*)`), "${1}" + Mask},
	{regexp.MustCompile(`(?i)(identified\s+(?:with\s+\S+\s+)?by\s+)('[^'\r\n]*'|"[^"\r\n]*")`), "${1}'" + Mask + "'"},
	{regexp.MustCompile(`(?i)(\bmysql(?:dump|admin)?\b[^\r\n]*?\s-p)[^\s-][^\s]*`), "${1}" + Mask},
	// crypt(3) and argon2 hashes, JWTs, well-known token formats
	{regexp.MustCompile(`\$(?:1|2[abxy]?|5|6|y|argon2id?)\$[^\s:"']+`), Mask},
	{regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]*`), Mask},
	{regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|sk-[A-Za-z0-9_-]{16,}|xox[abprs]-[A-Za-z0-9-]{10,}|A(?:KIA|SIA)[A-Z0-9]{16}|AIza[A-Za-z0-9_-]{30,}|glpat-[A-Za-z0-9_-]{16,})\b`), Mask},
	{regexp.MustCompile(`(?i)(otpauth://)[^\s"']+`), "${1}" + Mask},
}

var (
	ip4 = regexp.MustCompile(`\b(?:(?:25[0-5]|2[0-4]\d|1?\d?\d)\.){3}(?:25[0-5]|2[0-4]\d|1?\d?\d)\b`)
	mac = regexp.MustCompile(`\b(?:[0-9a-fA-F]{2}:){5}[0-9a-fA-F]{2}\b`)
	ip6 = regexp.MustCompile(`\b(?:[0-9a-fA-F]{1,4}:){3,7}[0-9a-fA-F]{1,4}\b|\b(?:[0-9a-fA-F]{1,4}:){1,6}:(?:[0-9a-fA-F]{1,4}(?::[0-9a-fA-F]{1,4})*)?`)
)

// Redact masks credentials. Pattern matching cannot be complete, which the
// interface and the reports say openly.
func Redact(s string) string {
	for _, r := range rules {
		s = r.re.ReplaceAllString(s, r.repl)
	}
	return s
}

// RedactNetwork additionally masks IP and MAC addresses.
func RedactNetwork(s string) string {
	s = mac.ReplaceAllString(s, "[MAC]")
	s = ip4.ReplaceAllStringFunc(s, func(a string) string {
		if strings.HasPrefix(a, "127.") || a == "0.0.0.0" {
			return a
		}
		return "[IP]"
	})
	return ip6.ReplaceAllString(s, "[IP6]")
}

var secretKey = regexp.MustCompile(`(?i)(password|passwort|passwd|passphrase|secret|token|api_?key|private_?key|cookie|authorization)`)

// RedactJSON encodes v with every string masked individually. Masking the
// encoded text instead could cut through escapes and leave remainders behind.
func RedactJSON(v any, mask func(string) string) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var tree any
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	if err := d.Decode(&tree); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	e := json.NewEncoder(&out)
	e.SetEscapeHTML(false)
	e.SetIndent("", " ")
	err = e.Encode(maskTree(tree, mask))
	return out.Bytes(), err
}

func maskTree(v any, mask func(string) string) any {
	switch x := v.(type) {
	case string:
		return mask(x)
	case []any:
		for i := range x {
			x[i] = maskTree(x[i], mask)
		}
	case map[string]any:
		for k, y := range x {
			if s, ok := y.(string); ok && s != "" && secretKey.MatchString(k) {
				x[k] = Mask
			} else {
				x[k] = maskTree(y, mask)
			}
		}
	}
	return v
}
