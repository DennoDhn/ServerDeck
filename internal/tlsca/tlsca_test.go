package tlsca

import (
	"crypto/x509"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestIssue(t *testing.T) {
	d := t.TempDir()
	f := Files{filepath.Join(d, "ca.crt"), filepath.Join(d, "ca.key"), filepath.Join(d, "s.crt"), filepath.Join(d, "s.key"), os.Getgid()}
	hosts := []string{"nas.local", "192.168.1.5", "fd00::5"}
	if err := f.Issue(hosts, "nas", false); err != nil {
		t.Fatal(err)
	}
	ca1, _ := os.ReadFile(f.CACert)
	for p, mode := range map[string]os.FileMode{f.CAKey: 0o600, f.Key: 0o640} {
		if st, _ := os.Stat(p); st.Mode().Perm() != mode {
			t.Errorf("%s: %v", p, st.Mode())
		}
	}
	r := &Reloader{Cert: f.Cert, Key: f.Key}
	exp, err := r.Expiry()
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Until(exp); d > 825*24*time.Hour || d < 390*24*time.Hour {
		t.Error("validity", d)
	}
	if err := f.Issue(hosts, "nas", false); err != nil { // renewal keeps the authority
		t.Fatal(err)
	}
	if ca2, _ := os.ReadFile(f.CACert); string(ca1) != string(ca2) {
		t.Error("renewal replaced the authority")
	}
	// The authority must be useless for any other host.
	key, _ := os.ReadFile(f.CAKey)
	for _, h := range []string{"apple.com", "192.168.1.6"} {
		if _, _, err := NewLeaf(ca1, key, []string{h}); err == nil {
			t.Error("authority signs for", h)
		}
	}
	c, _ := Parse(ca1)
	if !c.PermittedDNSDomainsCritical || c.KeyUsage&x509.KeyUsageCertSign == 0 || !c.MaxPathLenZero {
		t.Error("constraints missing")
	}
	if len(Fingerprint(c)) != 95 {
		t.Error(Fingerprint(c))
	}
}
