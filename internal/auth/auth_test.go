package auth

import (
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
)

const pw = "korrekt-Pferd-Batterie"

func store(t *testing.T) *Store {
	t.Helper()
	s, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Add("anna", Admin, pw); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestPassword(t *testing.T) {
	s := store(t)
	u, _ := s.Get("anna")
	if strings.Contains(u.Hash, pw) || !strings.HasPrefix(u.Hash, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Fatal(u.Hash)
	}
	if _, err := s.Authenticate("anna", pw, ""); err != nil {
		t.Fatal(err)
	}
	for _, c := range [][2]string{{"anna", "falsch-falsch"}, {"anna", ""}, {"bert", pw}, {"", ""}, {"anna", strings.Repeat("x", 5000)}} {
		if _, err := s.Authenticate(c[0], c[1], ""); err == nil {
			t.Errorf("accepted %q", c)
		}
	}
	for _, p := range []string{"kurz", "aaaaaaaaaaaaaaa", "passwort12345", "meine-anna-kennung", "serverdeck-2026"} {
		if CheckPasswordPolicy("anna", p) == nil {
			t.Errorf("weak password accepted: %s", p)
		}
	}
	for _, h := range []string{"", "x", "$argon2id$v=19$m=99999999,t=1,p=1$AAAA$AAAA", "$argon2i$v=19$m=8,t=1,p=1$$"} {
		if VerifyPassword(h, "") {
			t.Errorf("verified %q", h)
		}
	}
}

func TestExternalChangeIsNoticed(t *testing.T) {
	d := t.TempDir()
	a, _ := OpenStore(d)
	b, _ := OpenStore(d)
	if err := a.Add("anna", Viewer, pw); err != nil {
		t.Fatal(err)
	}
	if _, ok := b.Get("anna"); !ok {
		t.Fatal("second store does not see the new user")
	}
	if a.Add("anna", Viewer, pw) == nil || a.Add("../x", Viewer, pw) == nil || a.Add("carl", "root", pw) == nil {
		t.Fatal("invalid user accepted")
	}
}

func TestTOTP(t *testing.T) {
	s := store(t)
	now := time.Unix(1_800_000_000, 0)
	s.Now = func() time.Time { return now }
	secret, url, err := NewTOTP("host", "anna")
	if err != nil || !strings.HasPrefix(url, "otpauth://totp/") {
		t.Fatal(err, url)
	}
	if s.SetTOTP("anna", secret, "000000") == nil {
		t.Fatal("wrong code enabled TOTP")
	}
	code, _ := totp.GenerateCode(secret, now)
	if err := s.SetTOTP("anna", secret, code); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate("anna", pw, ""); err != ErrTOTPNeeded {
		t.Fatal(err)
	}
	if _, err := s.Authenticate("anna", "falsch-falsch", ""); err != ErrCredentials {
		t.Fatal("a wrong password must not reveal that TOTP is active")
	}
	if _, err := s.Authenticate("anna", pw, code); err != ErrCredentials {
		t.Fatal("code was accepted twice")
	}
	now = now.Add(30 * time.Second)
	code, _ = totp.GenerateCode(secret, now)
	if _, err := s.Authenticate("anna", pw, code); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate("anna", pw, code); err != ErrCredentials {
		t.Fatal("replay accepted")
	}
}

func TestSessions(t *testing.T) {
	st := store(t)
	u, _ := st.Get("anna")
	now := time.Now()
	s := NewSessions(30*time.Minute, 2*time.Hour)
	s.Now = func() time.Time { return now }
	tok, x := s.Create(u, "1.2.3.4", "ua")
	if _, _, ok := s.Get(tok, st.Get); !ok {
		t.Fatal("fresh session rejected")
	}
	if !x.CheckCSRF(x.CSRF) || x.CheckCSRF("") || x.CheckCSRF("x") {
		t.Fatal("csrf")
	}
	if !s.Confirmed(x) {
		t.Fatal("login counts as confirmation")
	}
	now = now.Add(6 * time.Minute)
	x, _, _ = s.Get(tok, st.Get)
	if s.Confirmed(x) {
		t.Fatal("confirmation must expire")
	}
	for range 5 { // regular use up to the absolute limit
		now = now.Add(25 * time.Minute)
		s.Get(tok, st.Get)
	}
	if _, _, ok := s.Get(tok, st.Get); ok {
		t.Fatal("absolute lifetime ignored")
	}
	tok, _ = s.Create(u, "", "")
	now = now.Add(31 * time.Minute)
	if _, _, ok := s.Get(tok, st.Get); ok {
		t.Fatal("idle timeout ignored")
	}
	tok, _ = s.Create(u, "", "")
	if err := st.SetPassword("anna", "ganz-anderes-Wort"); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := s.Get(tok, st.Get); ok {
		t.Fatal("session survived a password change")
	}
}

func TestThrottle(t *testing.T) {
	th := NewThrottle()
	now := time.Now()
	th.Now = func() time.Time { return now }
	a, b := netip.MustParseAddr("192.168.1.2"), netip.MustParseAddr("192.168.1.3")
	for i := range throttlePerIP {
		if th.Begin(a) != 0 {
			t.Fatal("blocked at", i)
		}
	}
	if th.Begin(a) <= 0 {
		t.Fatal("not blocked")
	}
	if th.Begin(b) != 0 {
		t.Fatal("other client blocked")
	}
	now = now.Add(throttleWindow)
	if th.Begin(a) != 0 {
		t.Fatal("block does not expire")
	}
	x, y := netip.MustParseAddr("fe80::1"), netip.MustParseAddr("fe80::2")
	for range throttlePerIP {
		th.Begin(x)
	}
	if th.Begin(y) <= 0 {
		t.Fatal("IPv6 clients must share a /64 bucket")
	}
}
