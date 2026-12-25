package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"net/netip"
	"sync"
	"time"
)

// Session lives in memory only: nothing about it reaches the disk, and a
// restart of the service signs everyone out.
type Session struct {
	User     string
	CSRF     string
	Created  time.Time
	LastSeen time.Time
	Remote   string
	Agent    string
	ID       string // public handle for the session list, not the token

	confirmed time.Time
	changed   time.Time // User.Changed at login; a mismatch ends the session
	key       [32]byte
}

type Sessions struct {
	mu   sync.Mutex
	m    map[[32]byte]*Session
	Idle time.Duration
	Max  time.Duration
	Now  func() time.Time
}

const (
	maxSessions   = 64
	ConfirmWindow = 5 * time.Minute
)

func NewSessions(idle, maxAge time.Duration) *Sessions {
	return &Sessions{m: map[[32]byte]*Session{}, Idle: idle, Max: maxAge, Now: time.Now}
}

func token() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func (s *Sessions) expired(x *Session, now time.Time) bool {
	return now.Sub(x.LastSeen) > s.Idle || now.Sub(x.Created) > s.Max
}

func (s *Sessions) Create(u User, remote, agent string) (tok string, sess Session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.Now()
	var oldest *Session
	for k, x := range s.m {
		if s.expired(x, now) {
			delete(s.m, k)
		} else if oldest == nil || x.LastSeen.Before(oldest.LastSeen) {
			oldest = x
		}
	}
	if len(s.m) >= maxSessions {
		delete(s.m, oldest.key)
	}
	tok = token()
	if len(agent) > 200 {
		agent = agent[:200]
	}
	x := &Session{User: u.Name, CSRF: token(), Created: now, LastSeen: now, Remote: remote,
		Agent: agent, ID: token()[:12], changed: u.Changed, confirmed: now, key: sha256.Sum256([]byte(tok))}
	s.m[x.key] = x
	return tok, *x
}

// Get returns a copy of the session and refreshes its idle timer. Sessions end
// when the account changed (password, second factor) after they were created.
func (s *Sessions) Get(tok string, lookup func(string) (User, bool)) (Session, User, bool) {
	if len(tok) != 43 {
		return Session{}, User{}, false
	}
	k := sha256.Sum256([]byte(tok))
	s.mu.Lock()
	defer s.mu.Unlock()
	x := s.m[k]
	if x == nil {
		return Session{}, User{}, false
	}
	u, ok := lookup(x.User)
	now := s.Now()
	if !ok || !u.Changed.Equal(x.changed) || s.expired(x, now) {
		delete(s.m, k)
		return Session{}, User{}, false
	}
	x.LastSeen = now
	return *x, u, true
}

func (x Session) CheckCSRF(got string) bool {
	return subtle.ConstantTimeCompare([]byte(x.CSRF), []byte(got)) == 1
}

func (s *Sessions) Confirmed(x Session) bool {
	d := s.Now().Sub(x.confirmed)
	return d >= 0 && d < ConfirmWindow
}

func (s *Sessions) Confirm(x Session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p := s.m[x.key]; p != nil {
		p.confirmed = s.Now()
	}
}

// Rebind keeps the current session valid after its own account change and drops
// all other sessions of that user.
func (s *Sessions) Rebind(x Session, u User) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, p := range s.m {
		switch {
		case k == x.key:
			p.changed = u.Changed
		case p.User == u.Name:
			delete(s.m, k)
		}
	}
}

func (s *Sessions) Delete(x Session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, x.key)
}

func (s *Sessions) DeleteID(user, id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, p := range s.m {
		if p.User == user && p.ID == id {
			delete(s.m, k)
			return true
		}
	}
	return false
}

func (s *Sessions) ForUser(user string) []Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Session{}
	for _, p := range s.m {
		if p.User == user && !s.expired(p, s.Now()) {
			out = append(out, *p)
		}
	}
	return out
}

// Throttle limits failed logins per client network and across all clients.
type Throttle struct {
	mu     sync.Mutex
	m      map[netip.Prefix][]time.Time
	global []time.Time
	Now    func() time.Time
}

const (
	throttleWindow = 5 * time.Minute
	throttlePerIP  = 5
	throttleGlobal = 50
)

func NewThrottle() *Throttle {
	return &Throttle{m: map[netip.Prefix][]time.Time{}, Now: time.Now}
}

func bucket(a netip.Addr) netip.Prefix {
	a = a.Unmap().WithZone("")
	bits := 32
	if a.Is6() {
		bits = 64
	}
	p, _ := a.Prefix(bits)
	return p
}

func recent(ts []time.Time, now time.Time) []time.Time {
	for len(ts) > 0 && now.Sub(ts[0]) >= throttleWindow {
		ts = ts[1:]
	}
	return ts
}

// Begin reserves an attempt. A positive duration means the client has to wait.
// Reserving before the password check keeps parallel requests from slipping past.
func (t *Throttle) Begin(a netip.Addr) time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	now, b := t.Now(), bucket(a)
	for k, v := range t.m {
		if v = recent(v, now); len(v) == 0 {
			delete(t.m, k)
		} else {
			t.m[k] = v
		}
	}
	t.global = recent(t.global, now)
	if v := t.m[b]; len(v) >= throttlePerIP {
		return throttleWindow - now.Sub(v[0])
	}
	if len(t.global) >= throttleGlobal {
		return throttleWindow - now.Sub(t.global[0])
	}
	t.m[b] = append(t.m[b], now)
	t.global = append(t.global, now)
	return 0
}

// Success clears the client's record after a correct login.
func (t *Throttle) Success(a netip.Addr) {
	t.mu.Lock()
	defer t.mu.Unlock()
	b := bucket(a)
	if n := len(t.m[b]); n > 0 && len(t.global) > 0 {
		t.global = t.global[:max(0, len(t.global)-1)]
	}
	delete(t.m, b)
}
