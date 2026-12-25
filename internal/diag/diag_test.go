package diag

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// Obviously fake values, assembled at run time so that secret scanners stay quiet.
var x = strings.Repeat("Zz9", 12)

func TestRedact(t *testing.T) {
	in := []string{
		"password=" + x, "mysql_password: " + x, `"password": "` + x + `"`, "DB_PASS_WORD_TOKEN=" + x, "passwort = '" + x + "'",
		"Authorization: Bearer " + x, "curl -H 'X-Api-Key: " + x + "'", "https://user:" + x + "@host/", "mysqldump -uroot -p" + x + " db",
		"--password " + x, "gh" + "p_" + x, "sk" + "-ant-" + x, "AK" + "IA" + "ABCDEFGHIJKLMNOP" + " " + "token=" + x,
		"-----BEGIN OPENSSH PRIVATE " + "KEY-----\n" + x + "\n-----END OPENSSH PRIVATE " + "KEY-----",
		"-----BEGIN RSA PRIVATE " + "KEY-----\n" + x, // cut off by a tail
		"root:$6$salt$" + x + ":0:0", "IDENTIFIED BY '" + x + "'", "ey" + "J" + x + "." + x + "." + x, "Cookie: sid=" + x,
		"otpauth://totp/a?secret=" + x, "Accepted key; api-key=" + x,
	}
	for _, s := range in {
		if out := Redact(s); strings.Contains(out, "Zz9Zz9") {
			t.Errorf("%q -> %q", s, out)
		}
	}
	for _, s := range []string{"Dec 25 10:00:00 nas sshd[812]: Failed password for root from 192.168.1.9 port 22 ssh2",
		"pkg: installed nginx-1.28.0", "Uptime 3 days", "token ring detected", "basic setup finished"} {
		if out := Redact(s); out != s {
			t.Errorf("over-redacted %q -> %q", s, out)
		}
	}
}

func TestRedactJSONKeepsSyntax(t *testing.T) {
	v := map[string]any{"out": "pw=\"" + x + "\"\nsecret=" + x + "\\\nnext", "token": x, "n": 5, "l": []string{"password=" + x}}
	b, err := RedactJSON(v, Redact)
	if err != nil || !json.Valid(b) {
		t.Fatal(err, string(b))
	}
	if strings.Contains(string(b), "Zz9Zz9") {
		t.Fatalf("%s", b)
	}
	var back map[string]any
	if json.Unmarshal(b, &back) != nil || !strings.HasSuffix(back["out"].(string), "\nnext") {
		t.Fatal(back)
	}
}

func TestRedactNetwork(t *testing.T) {
	out := RedactNetwork("from 192.168.178.20 via 58:9c:fc:00:11:22 and 2003:e1:abc::1 fe80:0:0:0:1:2:3:4 at 12:34:56 on 127.0.0.1")
	if out != "from [IP] via [MAC] and [IP6] [IP6] at 12:34:56 on 127.0.0.1" {
		t.Fatal(out)
	}
}

func TestParseLine(t *testing.T) {
	now := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	l := ParseLine("Dec 31 23:59:58 nas kernel: ahcich0: Timeout on slot 3", now)
	if l.Time == nil || l.Time.Year() != 2026 || l.Proc != "kernel" || l.Level != "warn" {
		t.Fatalf("%+v", l)
	}
	l = ParseLine("Jan  2 01:02:03 nas sshd[99]: Failed password for x", now)
	if l.Time == nil || l.Time.Day() != 2 || l.Proc != "sshd" || l.Level != "error" {
		t.Fatalf("%+v", l)
	}
	l = ParseLine("<13>1 2026-12-25T10:00:00.123456+01:00 nas syslogd - - - restart", now)
	if l.Time == nil || l.Proc != "syslogd" {
		t.Fatalf("%+v", l)
	}
	if l = ParseLine("freier Text", now); l.Time != nil || l.Msg != "freier Text" {
		t.Fatalf("%+v", l)
	}
}

func TestSelect(t *testing.T) {
	r := time.Now().Format("Jan _2 15:04:05")
	text := "Jan  1 00:00:00 h a: old error\n" + r + " h a: one\n" + r + " h b: error two\n"
	l, _ := Select(text, Filter{Limit: 10})
	if len(l) != 3 || l[0].Proc != "b" {
		t.Fatal(l)
	}
	if l, _ = Select(text, Filter{Limit: 10, Level: "error", Since: time.Now().Add(-time.Hour)}); len(l) != 1 {
		t.Fatal(l)
	}
	if l, more := Select(text, Filter{Limit: 1, Q: "ERROR"}); len(l) != 1 || !more {
		t.Fatal(l, more)
	}
	if csvSafe("=cmd()") != "'=cmd()" {
		t.Fatal("csv injection")
	}
}
