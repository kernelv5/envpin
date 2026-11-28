package auth

import (
	"encoding/base64"
	"net/http"
	"sync"
	"time"

	"github.com/kernelv5/envpin/internal/crypto"
)

// Cookie and header names used by the web UI.
const (
	SessionCookie = "envpin_session"
	CSRFHeader    = "X-CSRF-Token"
)

// Session is a logged-in web UI session. It lives in server memory only.
type Session struct {
	ID       string
	CSRF     string
	UserID   string
	Created  time.Time
	LastSeen time.Time
}

// Sessions stores web sessions with an idle timeout (auto-lock).
type Sessions struct {
	mu      sync.Mutex
	byID    map[string]*Session
	timeout time.Duration
	now     func() time.Time
}

// NewSessions creates a session store; idle is the auto-lock timeout.
func NewSessions(idle time.Duration) *Sessions {
	if idle <= 0 {
		idle = 15 * time.Minute
	}
	return &Sessions{byID: map[string]*Session{}, timeout: idle, now: time.Now}
}

// SetIdleTimeout changes the auto-lock timeout for all sessions.
func (s *Sessions) SetIdleTimeout(d time.Duration) {
	if d <= 0 {
		return
	}
	s.mu.Lock()
	s.timeout = d
	s.mu.Unlock()
}

// IdleTimeout returns the current auto-lock timeout.
func (s *Sessions) IdleTimeout() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.timeout
}

func randomID() (string, error) {
	b, err := crypto.RandomBytes(32)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// New creates a session for userID.
func (s *Sessions) New(userID string) (*Session, error) {
	id, err := randomID()
	if err != nil {
		return nil, err
	}
	csrf, err := randomID()
	if err != nil {
		return nil, err
	}
	now := s.now()
	sess := &Session{ID: id, CSRF: csrf, UserID: userID, Created: now, LastSeen: now}
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, v := range s.byID { // drop expired sessions
		if now.Sub(v.LastSeen) > s.timeout {
			delete(s.byID, k)
		}
	}
	s.byID[id] = sess
	c := *sess
	return &c, nil
}

// Get returns a live session and refreshes its idle timer. Expired sessions are removed.
func (s *Sessions) Get(id string) (*Session, bool) { return s.lookup(id, true) }

func (s *Sessions) lookup(id string, touch bool) (*Session, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.byID[id]
	if !ok {
		return nil, false
	}
	now := s.now()
	if now.Sub(sess.LastSeen) > s.timeout {
		delete(s.byID, id)
		return nil, false
	}
	if touch {
		sess.LastSeen = now
	}
	c := *sess
	return &c, true
}

// Delete ends a session.
func (s *Sessions) Delete(id string) {
	s.mu.Lock()
	delete(s.byID, id)
	s.mu.Unlock()
}

// DeleteUser ends every session of a user (e.g. after deletion or password reset).
func (s *Sessions) DeleteUser(userID string) {
	s.mu.Lock()
	for k, v := range s.byID {
		if v.UserID == userID {
			delete(s.byID, k)
		}
	}
	s.mu.Unlock()
}

// Clear ends every session (e.g. after a restore replaced all users).
func (s *Sessions) Clear() {
	s.mu.Lock()
	s.byID = map[string]*Session{}
	s.mu.Unlock()
}

// NewCookie returns the session cookie: HttpOnly, SameSite=Strict, Secure on HTTPS.
func NewCookie(sess *Session, secure bool) *http.Cookie {
	//nolint:gosec // G124: Secure is deliberately conditional (SPEC 4: Secure on HTTPS); forcing it would break the web UI login on plain-HTTP loopback. HttpOnly and SameSite=Strict are set.
	return &http.Cookie{
		Name:     SessionCookie,
		Value:    sess.ID,
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteStrictMode,
	}
}

// ClearCookie returns a cookie that removes the session cookie.
func ClearCookie(secure bool) *http.Cookie {
	//nolint:gosec // G124: same as NewCookie, Secure mirrors the request scheme (SPEC 4); HttpOnly and SameSite=Strict are set.
	return &http.Cookie{Name: SessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: secure, SameSite: http.SameSiteStrictMode}
}
