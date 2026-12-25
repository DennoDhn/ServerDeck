package config

import (
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const base = `{"schema":1,"listen":["127.0.0.1:8443"],"hostnames":["localhost"]%s}`

func parse(extra string) error {
	_, err := Parse([]byte(strings.Replace(base, "%s", extra, 1)))
	return err
}

func TestValidation(t *testing.T) {
	if err := parse(""); err != nil {
		t.Fatal(err)
	}
	bad := map[string]string{
		"unknown field":      `,"surprise":1`,
		"root as user":       `,"run_as":"root"`,
		"critical service":   `,"services":[{"name":"sshd","actions":["restart"]}]`,
		"service injection":  `,"services":[{"name":"x;reboot"}]`,
		"option as service":  `,"services":[{"name":"-e"}]`,
		"unknown action":     `,"services":[{"name":"nginx","actions":["reload"]}]`,
		"relative root":      `,"roots":[{"id":"a","name":"A","path":"srv"}]`,
		"unclean root":       `,"roots":[{"id":"a","name":"A","path":"/srv/../etc"}]`,
		"log outside":        `,"logs":[{"id":"a","name":"A","path":"/etc/master.passwd"}]`,
		"duplicate id":       `,"roots":[{"id":"a","name":"A","path":"/srv/a"},{"id":"a","name":"B","path":"/srv/b"}]`,
		"backup traversal":   `,"roots":[{"id":"a","name":"A","path":"/srv/a"}],"backup":{"keep":1,"max_total_mb":1,"sets":[{"id":"b","name":"B","root":"a","paths":["../x"]}]}`,
		"everyone may enter": `,"allowed_networks":["0.0.0.0/0"]`,
	}
	for name, extra := range bad {
		if parse(extra) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	for _, l := range []string{"192.168.1.5:8080", "0.0.0.0:80", "8.8.8.8:443"} {
		if _, err := Parse([]byte(`{"schema":1,"listen":["` + l + `"],"hostnames":["x"]}`)); err == nil {
			t.Errorf("plain HTTP on %s accepted", l)
		}
	}
	if _, err := Parse([]byte(`{"schema":1,"listen":["8.8.8.8:443"],"hostnames":["x"],"tls":{"cert":"/c","key":"/k"}}`)); err == nil {
		t.Error("public listen address accepted")
	}
}

func TestProtectedRoots(t *testing.T) {
	d := t.TempDir()
	link := filepath.Join(d, "link")
	if err := os.Symlink("/etc", link); err != nil {
		t.Fatal(err)
	}
	for p, ok := range map[string]bool{"/": false, "/etc": false, "/etc/rc.d": false, "/var": false, link: false,
		"/var/db/serverdeck": false, "/var/db/serverdeck/state": false, "/var/db/serverdeck/projects": true, "/srv/game": true} {
		f := filepath.Join(d, "c.json")
		if err := os.WriteFile(f, []byte(strings.Replace(base, "%s", `,"roots":[{"id":"a","name":"A","path":"`+p+`"}]`, 1)), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(f); (err == nil) != ok {
			t.Errorf("%s: err=%v", p, err)
		}
	}
}

func TestAllowedAddr(t *testing.T) {
	c, err := Parse([]byte(strings.Replace(base, "%s", "", 1)))
	if err != nil {
		t.Fatal(err)
	}
	for a, want := range map[string]bool{"127.0.0.1": true, "192.168.178.20": true, "::ffff:192.168.1.1": true, "fe80::1%em0": true,
		"8.8.8.8": false, "2001:db8::1": false, "::ffff:1.1.1.1": false} {
		if got := c.AllowedAddr(netip.MustParseAddr(a)); got != want {
			t.Errorf("%s: %v", a, got)
		}
	}
}

func TestExampleConfigs(t *testing.T) {
	m, _ := filepath.Glob("../../examples/*.json")
	for _, f := range m {
		if _, err := Load(f); err != nil {
			t.Error(err)
		}
	}
}
