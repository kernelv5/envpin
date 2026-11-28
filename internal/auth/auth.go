package auth

import (
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/kernelv5/envpin/internal/crypto"
	"github.com/kernelv5/envpin/internal/store"
)

// Authentication errors. Messages are safe to return to clients.
var (
	ErrUnauthenticated = errors.New("missing, invalid, expired or revoked credentials")
	ErrRateLimited     = errors.New("too many failed authentication attempts; try again in a minute")
	ErrCSRF            = errors.New("missing or invalid CSRF token")
)

// Authenticator resolves the caller of a request.
type Authenticator struct {
	Store    *store.Store
	Sessions *Sessions
	Limiter  *Limiter
	now      func() time.Time
}

// NewAuthenticator wires an authenticator. The limiter defaults to 10 failures/minute.
func NewAuthenticator(st *store.Store, sessions *Sessions, limiter *Limiter) *Authenticator {
	if limiter == nil {
		limiter = NewLimiter(10, time.Minute)
	}
	return &Authenticator{Store: st, Sessions: sessions, Limiter: limiter, now: time.Now}
}

// ClientIP returns the peer IP from RemoteAddr. Proxy headers are ignored on purpose.
func ClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func safeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

// BearerToken extracts the token from an "Authorization: Bearer <token>" header.
func BearerToken(r *http.Request) (string, bool) {
	h := r.Header.Get("Authorization")
	if len(h) < 7 || !strings.EqualFold(h[:7], "bearer ") {
		return "", false
	}
	return strings.TrimSpace(h[7:]), true
}

// limitKey groups clients for the failed-auth limiter: the IPv4 address, or the /64
// prefix for IPv6 (one host usually controls a whole /64).
func limitKey(r *http.Request) string {
	ip := net.ParseIP(ClientIP(r))
	if ip == nil {
		return ClientIP(r)
	}
	if v4 := ip.To4(); v4 != nil {
		return v4.String()
	}
	return ip.Mask(net.CIDRMask(64, 128)).String() + "/64"
}

// Authenticate checks a Bearer token, or else the session cookie (with CSRF for
// state-changing methods). Invalid tokens count toward the per-IP limit. Bad session
// cookies do not: session IDs are 256-bit random (not guessable), and an expired
// cookie in an open browser tab must not lock its user out of logging in again.
func (a *Authenticator) Authenticate(r *http.Request) (*Principal, error) {
	ip := limitKey(r)
	if a.Limiter.Blocked(ip) {
		return nil, ErrRateLimited
	}
	if tok, ok := BearerToken(r); ok {
		p, err := a.authToken(tok)
		if err != nil {
			a.Limiter.Fail(ip)
		}
		return p, err
	}
	if c, err := r.Cookie(SessionCookie); err == nil && c.Value != "" {
		return a.authSession(r, c.Value)
	}
	return nil, ErrUnauthenticated
}

// AuthenticateToken checks a plain token (used by MCP, which accepts Bearer only).
func (a *Authenticator) AuthenticateToken(r *http.Request) (*Principal, error) {
	ip := limitKey(r)
	if a.Limiter.Blocked(ip) {
		return nil, ErrRateLimited
	}
	tok, ok := BearerToken(r)
	if !ok {
		return nil, ErrUnauthenticated
	}
	p, err := a.authToken(tok)
	if err != nil {
		a.Limiter.Fail(ip)
	}
	return p, err
}

func (a *Authenticator) authToken(plain string) (*Principal, error) {
	if !LooksLikeToken(plain) {
		return nil, ErrUnauthenticated
	}
	h := HashToken(plain)
	t, err := a.Store.GetTokenByHash(h)
	if err != nil || !crypto.Equal([]byte(h), []byte(t.Hash)) {
		return nil, ErrUnauthenticated
	}
	now := a.now()
	if t.ExpiresAt != nil && !now.Before(*t.ExpiresAt) {
		return nil, ErrUnauthenticated
	}
	u, err := a.Store.GetUser(t.UserID)
	if err != nil {
		return nil, ErrUnauthenticated
	}
	if t.LastUsedAt == nil || now.Sub(*t.LastUsedAt) > time.Minute {
		_ = a.Store.TouchToken(t.ID, now) // best effort; throttled to avoid a write per request
	}
	return &Principal{User: *u, Token: t}, nil
}

func (a *Authenticator) authSession(r *http.Request, id string) (*Principal, error) {
	sess, ok := a.Sessions.lookup(id, false)
	if !ok {
		return nil, ErrUnauthenticated
	}
	if !safeMethod(r.Method) {
		got := r.Header.Get(CSRFHeader)
		if got == "" || !crypto.Equal([]byte(got), []byte(sess.CSRF)) {
			return nil, ErrCSRF // does not refresh the idle timer
		}
	}
	if sess, ok = a.Sessions.Get(id); !ok {
		return nil, ErrUnauthenticated
	}
	u, err := a.Store.GetUser(sess.UserID)
	if err != nil {
		a.Sessions.Delete(id)
		return nil, ErrUnauthenticated
	}
	return &Principal{User: *u, SessionID: sess.ID}, nil
}

// dummyHash keeps login timing similar for unknown users. Computed lazily so CLI
// start-up never pays for an Argon2id hash.
var dummyHash = sync.OnceValue(func() string {
	h, _ := crypto.HashPassword("envpin-timing-equalizer")
	return h
})

// Login verifies a username and password and opens a web session.
func (a *Authenticator) Login(r *http.Request, name, password string) (*Session, *store.User, error) {
	ip := limitKey(r)
	if a.Limiter.Blocked(ip) {
		return nil, nil, ErrRateLimited
	}
	u, err := a.Store.GetUserByName(name)
	hash := dummyHash()
	if err == nil && u.PasswordHash != "" {
		hash = u.PasswordHash
	}
	ok := crypto.VerifyPassword(password, hash)
	if err != nil || u.PasswordHash == "" || !ok {
		a.Limiter.Fail(ip)
		return nil, nil, ErrUnauthenticated
	}
	sess, err := a.Sessions.New(u.ID)
	if err != nil {
		return nil, nil, err
	}
	return sess, u, nil
}
