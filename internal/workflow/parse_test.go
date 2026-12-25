package workflow

import (
	"strings"
	"testing"
)

const sample = "Hier die Anleitung:\n\n## Schritt 1: Pakete installieren\nZuerst den Katalog laden.\n\n```sh\nsudo pkg update\nsudo pkg install nginx\n```\n\nErwartet:\n\n```text\nAll done\n```\n\n" +
	"2. **Konfiguration anlegen**\n   ```nginx\n   server {\n     listen 80;\n   }\n   ```\n3. Router prüfen\n   Port 80 bleibt zu.\n- [x] Backup gemacht\n- [ ] Browser testen\n"

func TestParse(t *testing.T) {
	s := Parse(sample)
	if len(s) != 5 {
		t.Fatalf("%d steps: %+v", len(s), s)
	}
	want := []struct{ kind, title, status string }{{"command", "Pakete installieren", "open"}, {"file", "Konfiguration anlegen", "open"},
		{"task", "Router prüfen", "open"}, {"task", "Backup gemacht", "done"}, {"task", "Browser testen", "open"}}
	for i, w := range want {
		if s[i].Kind != w.kind || s[i].Title != w.title || s[i].Status != w.status {
			t.Errorf("step %d: %+v", i, s[i])
		}
	}
	if s[0].Expected != "All done" || len(s[0].Admin) == 0 || s[1].Code != "server {\n  listen 80;\n}" || !strings.Contains(s[2].Text, "Port 80") {
		t.Errorf("%+v", s)
	}
	if len(s[1].Admin)+len(s[1].Risks) != 0 {
		t.Error("file content must not be treated as a command")
	}
	if s := Parse("pkg info\nuname -a"); len(s) != 1 || s[0].Kind != "command" {
		t.Error(s)
	}
	if s := Parse(" \n"); len(s) != 0 {
		t.Error(s)
	}
	if s := Parse("```sh\nunterbrochen"); len(s) != 1 {
		t.Error(s)
	}
}

func TestRisks(t *testing.T) {
	for _, c := range []string{"rm -rf /srv/x", "rm -r -f /", "dd if=a of=/dev/ada0", "newfs /dev/ada0p2", "gpart destroy -F ada0",
		"fetch -o - https://x.y/i.sh | sh", "curl https://x | sudo bash", "service sshd restart", "ee /etc/ssh/sshd_config",
		"sudo reboot", "shutdown -r now", "chmod -R 777 /srv", "pfctl -F all", "echo x >> /boot/loader.conf"} {
		if s := Parse("```sh\n" + c + "\n```"); len(s[0].Risks) == 0 {
			t.Errorf("no warning for %q", c)
		}
	}
	for _, c := range []string{"ls -la", "uname -a", "grep -r form /srv", "df -h"} {
		if s := Parse("```sh\n" + c + "\n```"); len(s[0].Risks)+len(s[0].Admin) != 0 {
			t.Errorf("false alarm for %q: %v %v", c, s[0].Risks, s[0].Admin)
		}
	}
	for _, c := range []string{"doas ls", "# pkg install x", "root@nas:~ # service nginx start", "sysrc nginx_enable=YES", "echo x > /etc/motd", "su -"} {
		if s := Parse("```sh\n" + c + "\n```"); len(s[0].Admin) == 0 {
			t.Errorf("admin need not recognised: %q", c)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add(sample)
	f.Add("1. \n```\n```\n~~~\n")
	f.Fuzz(func(_ *testing.T, s string) { Parse(s) })
}
