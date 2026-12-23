// Package auth implements the single-admin login: password hashing, password
// policy, sessions and login rate limiting.
package auth

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"
	"time"
	"unicode"

	"stargate/internal/store"
)

const iterations = 600_000

// weakList holds passwords that are rejected even if they satisfy length rules.
var weakList = map[string]bool{"admin123456": true, "password123": true, "12345678": true, "123456789": true}

// ValidatePassword enforces the strong-password policy unless allowWeak
// (development only, STARGATE_ALLOW_WEAK_PASSWORD=1) is set; then only non-empty is required.
func ValidatePassword(pw string, allowWeak bool) error {
	if allowWeak {
		if pw == "" {
			return errors.New("密码不能为空")
		}
		return nil
	}
	if len(pw) < 10 {
		return errors.New("密码至少 10 个字符")
	}
	var lower, upper, digit, other bool
	for _, r := range pw {
		switch {
		case unicode.IsLower(r):
			lower = true
		case unicode.IsUpper(r):
			upper = true
		case unicode.IsDigit(r):
			digit = true
		default:
			other = true
		}
	}
	n := 0
	for _, ok := range []bool{lower, upper, digit, other} {
		if ok {
			n++
		}
	}
	if n < 3 {
		return errors.New("密码需包含大写、小写、数字、符号中的至少三类")
	}
	if weakList[strings.ToLower(pw)] {
		return errors.New("密码过于常见")
	}
	return nil
}

func Hash(pw string) (store.Auth, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return store.Auth{}, err
	}
	h, err := pbkdf2.Key(sha256.New, pw, salt, iterations, 32)
	if err != nil {
		return store.Auth{}, err
	}
	return store.Auth{Hash: base64.StdEncoding.EncodeToString(h), Salt: base64.StdEncoding.EncodeToString(salt), Iter: iterations}, nil
}

func Verify(a store.Auth, pw string) bool {
	salt, err := base64.StdEncoding.DecodeString(a.Salt)
	if err != nil || a.Iter <= 0 {
		return false
	}
	want, err := base64.StdEncoding.DecodeString(a.Hash)
	if err != nil {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, pw, salt, a.Iter, len(want))
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(got, want) == 1
}

// RandomPassword returns a strong random password that satisfies ValidatePassword.
func RandomPassword() string {
	const alpha = "abcdefghjkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	out := make([]byte, 0, 18)
	for _, x := range b {
		out = append(out, alpha[int(x)%len(alpha)])
	}
	return string(out) + "-9" // guarantees digit + symbol classes
}

// Ensure creates the admin account on first start. Credentials come from
// STARGATE_ADMIN_USER / STARGATE_ADMIN_PASSWORD when set (the password is validated);
// otherwise a random password is generated and returned once for the caller to print.
func Ensure(st *store.Store, envUser, envPass string, allowWeak bool) (generated string, err error) {
	if st.D.Auth.Hash != "" {
		return "", nil
	}
	user := envUser
	if user == "" {
		user = "admin"
	}
	pw := envPass
	if pw == "" {
		pw = RandomPassword()
		generated = pw
	} else if err := ValidatePassword(pw, allowWeak); err != nil {
		return "", err
	}
	a, err := Hash(pw)
	if err != nil {
		return "", err
	}
	a.Username = user
	st.D.Auth = a
	return generated, st.Save()
}

// SetCredentials replaces the username and password.
func SetCredentials(st *store.Store, user, pw string, allowWeak bool) error {
	user = strings.TrimSpace(user)
	if user == "" || len(user) > 64 {
		return errors.New("用户名无效")
	}
	if err := ValidatePassword(pw, allowWeak); err != nil {
		return err
	}
	a, err := Hash(pw)
	if err != nil {
		return err
	}
	a.Username = user
	return st.Update(func(d *store.Data) error { d.Auth = a; return nil })
}

// Sessions is the session table. It lives in memory; Persist additionally
// keeps it on disk (hashed tokens) so a restart does not log anyone out.
type Sessions struct {
	mu   sync.Mutex
	m    map[string]time.Time // key: sha256(token)
	ttl  time.Duration
	path string
}

func NewSessions(ttl time.Duration) *Sessions { return &Sessions{m: map[string]time.Time{}, ttl: ttl} }

// TTL is the lifetime of a new session.
func (s *Sessions) TTL() time.Duration { s.mu.Lock(); defer s.mu.Unlock(); return s.ttl }

// SetTTL changes the lifetime of sessions created from now on.
func (s *Sessions) SetTTL(d time.Duration) { s.mu.Lock(); s.ttl = d; s.mu.Unlock() }

func key(tok string) string {
	h := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(h[:])
}

// Persist loads the sessions stored in path and saves every later change there.
func (s *Sessions) Persist(path string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.path = path
	var m map[string]time.Time
	if b, err := os.ReadFile(path); err == nil && json.Unmarshal(b, &m) == nil {
		now := time.Now()
		for k, exp := range m {
			if now.Before(exp) {
				s.m[k] = exp
			}
		}
	}
}

// save writes the table (caller holds s.mu); failures only cost the persistence.
func (s *Sessions) save() {
	if s.path == "" {
		return
	}
	b, err := json.Marshal(s.m)
	if err != nil {
		return
	}
	tmp := s.path + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil {
		_ = os.Rename(tmp, s.path)
	}
}

func (s *Sessions) New() string { return s.NewTTL(s.TTL()) }

// NewTTL creates a session with its own lifetime.
func (s *Sessions) NewTTL(ttl time.Duration) string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	tok := base64.RawURLEncoding.EncodeToString(b)
	s.mu.Lock()
	s.m[key(tok)] = time.Now().Add(ttl)
	s.save()
	s.mu.Unlock()
	return tok
}

func (s *Sessions) Valid(tok string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := key(tok)
	exp, ok := s.m[k]
	if !ok {
		return false
	}
	if time.Now().After(exp) {
		delete(s.m, k)
		s.save()
		return false
	}
	return true
}

func (s *Sessions) Delete(tok string) { s.mu.Lock(); delete(s.m, key(tok)); s.save(); s.mu.Unlock() }
func (s *Sessions) Clear()            { s.mu.Lock(); s.m = map[string]time.Time{}; s.save(); s.mu.Unlock() }

// Limiter allows `max` failed attempts per key within `window`.
type Limiter struct {
	mu     sync.Mutex
	fails  map[string][]time.Time
	max    int
	window time.Duration
}

func NewLimiter(max int, window time.Duration) *Limiter {
	return &Limiter{fails: map[string][]time.Time{}, max: max, window: window}
}

func (l *Limiter) prune(key string) []time.Time {
	cut := time.Now().Add(-l.window)
	var keep []time.Time
	for _, t := range l.fails[key] {
		if t.After(cut) {
			keep = append(keep, t)
		}
	}
	l.fails[key] = keep
	return keep
}

func (l *Limiter) Blocked(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.prune(key)) >= l.max
}

func (l *Limiter) Fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.fails[key] = append(l.prune(key), time.Now())
}

func (l *Limiter) Reset(key string) { l.mu.Lock(); delete(l.fails, key); l.mu.Unlock() }
