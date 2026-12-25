// Package auth implements accounts, password hashing (Argon2id), optional TOTP,
// in-memory sessions and login throttling.
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/DennoDhn/ServerDeck/internal/fsutil"
	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"
	"golang.org/x/crypto/argon2"
)

type Role string

const (
	Viewer   Role = "viewer"   // read-only
	Operator Role = "operator" // files, workflows, configured services, backups
	Admin    Role = "admin"    // everything, including restores and privileged logs
)

func (r Role) rank() int { return slices.Index([]Role{Viewer, Operator, Admin}, r) }

func (r Role) Valid() bool           { return r.rank() >= 0 }
func (r Role) Allows(need Role) bool { return r.Valid() && need.Valid() && r.rank() >= need.rank() }

type User struct {
	Name     string    `json:"name"`
	Role     Role      `json:"role"`
	Hash     string    `json:"hash"`
	TOTP     string    `json:"totp,omitempty"`
	LastStep int64     `json:"totp_last_step,omitempty"`
	Changed  time.Time `json:"changed"`
}

// Argon2id parameters follow the OWASP minimum recommendation (19 MiB, t=2, p=1).
const (
	argonTime    = 2
	argonMemory  = 19 * 1024
	argonThreads = 1
	MinPassword  = 12
	maxPassword  = 256
)

var (
	ErrCredentials = errors.New("invalid credentials")
	ErrTOTPNeeded  = errors.New("one-time code required")
	ErrNoUser      = errors.New("no such user")
	nameRe         = regexp.MustCompile(`^[a-z][a-z0-9_-]{1,31}$`)
	hashSlot       = make(chan struct{}, 1) // one hash at a time bounds memory use
)

// release returns the 19 MiB working memory of a hash to the system at once.
// Logins are rare, and the server has better uses for that memory.
func release() {
	debug.FreeOSMemory()
	<-hashSlot
}

func HashPassword(pw string) string {
	salt := make([]byte, 16)
	_, _ = rand.Read(salt)
	hashSlot <- struct{}{}
	defer release()
	k := argon2.IDKey([]byte(pw), salt, argonTime, argonMemory, argonThreads, 32)
	e := base64.RawStdEncoding.EncodeToString
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemory, argonTime, argonThreads, e(salt), e(k))
}

func VerifyPassword(hash, pw string) bool {
	var v int
	var m, t uint32
	var p uint8
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	if _, err := fmt.Sscanf(parts[2], "v=%d", &v); err != nil || v != argon2.Version {
		return false
	}
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil || m > 256*1024 || t == 0 || t > 16 || p == 0 {
		return false
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(parts[4])
	want, err2 := base64.RawStdEncoding.DecodeString(parts[5])
	if err1 != nil || err2 != nil || len(want) < 16 {
		return false
	}
	hashSlot <- struct{}{}
	defer release()
	got := argon2.IDKey([]byte(pw), salt, t, m, p, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1
}

func CheckPasswordPolicy(name, pw string) error {
	switch n := utf8.RuneCountInString(pw); {
	case n < MinPassword:
		return fmt.Errorf("Das Passwort braucht mindestens %d Zeichen", MinPassword) //nolint:staticcheck // user-facing German
	case len(pw) > maxPassword:
		return errors.New("Das Passwort ist zu lang") //nolint:staticcheck
	}
	l := strings.ToLower(pw)
	if name != "" && strings.Contains(l, name) {
		return errors.New("Das Passwort darf den Benutzernamen nicht enthalten") //nolint:staticcheck
	}
	seen := map[rune]bool{}
	for _, r := range l {
		seen[r] = true
	}
	if len(seen) < 5 || strings.Contains(l, "serverdeck") || strings.HasPrefix(l, "passwor") || strings.HasPrefix(l, "12345") {
		return errors.New("Das Passwort ist zu leicht zu erraten") //nolint:staticcheck
	}
	return nil
}

// Store keeps accounts in one JSON file. The CLI and the service both use it;
// the service notices external changes through the file's modification time.
type Store struct {
	mu    sync.Mutex
	path  string
	mtime time.Time
	size  int64
	users []User
	dummy string
	Now   func() time.Time
}

func OpenStore(stateDir string) (*Store, error) {
	s := &Store{path: filepath.Join(stateDir, "users.json"), Now: time.Now}
	s.dummy = HashPassword(fsutil.RandHex(16))
	return s, s.reload()
}

func (s *Store) reload() error {
	st, err := os.Stat(s.path)
	if os.IsNotExist(err) {
		s.users, s.mtime, s.size = nil, time.Time{}, 0
		return nil
	}
	if err != nil {
		return err
	}
	if st.ModTime().Equal(s.mtime) && st.Size() == s.size {
		return nil
	}
	b, err := os.ReadFile(s.path)
	if err != nil {
		return err
	}
	var u []User
	if err := json.Unmarshal(b, &u); err != nil {
		return fmt.Errorf("users.json: %w", err)
	}
	s.users, s.mtime, s.size = u, st.ModTime(), st.Size()
	return nil
}

func (s *Store) save(users []User) error {
	if err := fsutil.WriteJSON(s.path, users, 0o600); err != nil {
		return err
	}
	s.mtime = time.Time{}
	return s.reload()
}

func (s *Store) List() ([]User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	err := s.reload()
	return slices.Clone(s.users), err
}

func (s *Store) Get(name string) (User, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reload() != nil {
		return User{}, false
	}
	i := slices.IndexFunc(s.users, func(u User) bool { return u.Name == name })
	if i < 0 {
		return User{}, false
	}
	return s.users[i], true
}

func (s *Store) Add(name string, role Role, pw string) error {
	if !nameRe.MatchString(name) {
		return fmt.Errorf("user name must match %s", nameRe)
	}
	if !role.Valid() {
		return errors.New("role must be viewer, operator or admin")
	}
	if err := CheckPasswordPolicy(name, pw); err != nil {
		return err
	}
	h := HashPassword(pw)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.reload(); err != nil {
		return err
	}
	if slices.ContainsFunc(s.users, func(u User) bool { return u.Name == name }) {
		return fmt.Errorf("user %q already exists", name)
	}
	return s.save(append(slices.Clone(s.users), User{Name: name, Role: role, Hash: h, Changed: s.Now().UTC()}))
}

func (s *Store) Remove(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.reload(); err != nil {
		return err
	}
	n := slices.DeleteFunc(slices.Clone(s.users), func(u User) bool { return u.Name == name })
	if len(n) == len(s.users) {
		return ErrNoUser
	}
	return s.save(n)
}

func (s *Store) update(name string, fn func(*User) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.reload(); err != nil {
		return err
	}
	n := slices.Clone(s.users)
	i := slices.IndexFunc(n, func(u User) bool { return u.Name == name })
	if i < 0 {
		return ErrNoUser
	}
	if err := fn(&n[i]); err != nil {
		return err
	}
	return s.save(n)
}

func (s *Store) SetPassword(name, pw string) error {
	if err := CheckPasswordPolicy(name, pw); err != nil {
		return err
	}
	h := HashPassword(pw)
	return s.update(name, func(u *User) error { u.Hash, u.Changed = h, s.Now().UTC(); return nil })
}

// SetTOTP stores a secret after verifying one code; an empty secret disables TOTP.
func (s *Store) SetTOTP(name, secret, code string) error {
	return s.update(name, func(u *User) error {
		if secret != "" {
			step, ok := matchTOTP(secret, code, s.Now())
			if !ok {
				return ErrCredentials
			}
			u.LastStep = step
		} else {
			u.LastStep = 0
		}
		u.TOTP, u.Changed = secret, s.Now().UTC()
		return nil
	})
}

func NewTOTP(host, name string) (secret, url string, err error) {
	k, err := totp.Generate(totp.GenerateOpts{Issuer: "ServerDeck", AccountName: name + "@" + host})
	if err != nil {
		return "", "", err
	}
	return k.Secret(), k.URL(), nil
}

func matchTOTP(secret, code string, now time.Time) (int64, bool) {
	code = strings.ReplaceAll(strings.TrimSpace(code), " ", "")
	for _, d := range []int64{0, -1, 1} {
		step := now.Unix()/30 + d
		ok, err := totp.ValidateCustom(code, secret, time.Unix(step*30, 0), totp.ValidateOpts{
			Period: 30, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1})
		if err == nil && ok {
			return step, true
		}
	}
	return 0, false
}

// VerifyPasswordOnly re-checks the password of a signed-in user.
func (s *Store) VerifyPasswordOnly(name, pw string) bool {
	u, ok := s.Get(name)
	return ok && len(pw) <= maxPassword && VerifyPassword(u.Hash, pw)
}

// Authenticate spends the same hashing effort for unknown users.
func (s *Store) Authenticate(name, pw, code string) (User, error) {
	u, ok := s.Get(name)
	hash := s.dummy
	if ok {
		hash = u.Hash
	}
	if len(pw) > maxPassword || !VerifyPassword(hash, pw) || !ok {
		return User{}, ErrCredentials
	}
	if u.TOTP == "" {
		return u, nil
	}
	if code == "" {
		return User{}, ErrTOTPNeeded
	}
	step, match := matchTOTP(u.TOTP, code, s.Now())
	if !match {
		return User{}, ErrCredentials
	}
	// Each code works once.
	err := s.update(name, func(u *User) error {
		if step <= u.LastStep {
			return ErrCredentials
		}
		u.LastStep = step
		return nil
	})
	return u, err
}
