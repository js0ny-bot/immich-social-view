package server

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

const cookieName = "isv_session"

// Auth implements single-user password login with stateless HMAC-signed
// session cookies. The signing key is persisted in the database so sessions
// survive restarts; rotating it (deleting the meta row) logs everyone out.
type Auth struct {
	password     []byte // plain, compared in constant time; or nil
	passwordHash []byte // bcrypt; or nil
	key          []byte
	ttl          time.Duration
	secure       bool
	now          func() time.Time

	failMu sync.Mutex
}

func NewAuth(password, passwordHash string, key []byte, ttl time.Duration, secure bool) *Auth {
	a := &Auth{key: key, ttl: ttl, secure: secure, now: time.Now}
	if passwordHash != "" {
		a.passwordHash = []byte(passwordHash)
	} else {
		a.password = []byte(password)
	}
	return a
}

// NewSessionKey returns a random hex key for cookie signing.
func NewSessionKey() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func (a *Auth) checkPassword(pw string) bool {
	if a.passwordHash != nil {
		return bcrypt.CompareHashAndPassword(a.passwordHash, []byte(pw)) == nil
	}
	// Hash both sides so the comparison is constant-time regardless of length.
	x, y := sha256.Sum256([]byte(pw)), sha256.Sum256(a.password)
	return subtle.ConstantTimeCompare(x[:], y[:]) == 1
}

// Login verifies the password; failures are serialised and delayed to slow
// down guessing.
func (a *Auth) Login(w http.ResponseWriter, pw string) bool {
	if !a.checkPassword(pw) {
		a.failMu.Lock()
		time.Sleep(time.Second)
		a.failMu.Unlock()
		return false
	}
	exp := a.now().Add(a.ttl)
	http.SetCookie(w, &http.Cookie{
		Name:     cookieName,
		Value:    a.sign(exp),
		Path:     "/",
		Expires:  exp,
		HttpOnly: true,
		Secure:   a.secure,
		SameSite: http.SameSiteLaxMode,
	})
	return true
}

func (a *Auth) Logout(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: a.secure, SameSite: http.SameSiteLaxMode,
	})
}

// token = base64url(expiry(8) | nonce(16)) "." base64url(hmac)
func (a *Auth) sign(exp time.Time) string {
	payload := make([]byte, 24)
	binary.BigEndian.PutUint64(payload, uint64(exp.Unix()))
	rand.Read(payload[8:])
	p := base64.RawURLEncoding.EncodeToString(payload)
	return p + "." + base64.RawURLEncoding.EncodeToString(a.mac(p))
}

func (a *Auth) mac(p string) []byte {
	m := hmac.New(sha256.New, a.key)
	m.Write([]byte("isv-session-v1:" + p))
	return m.Sum(nil)
}

var errBadSession = errors.New("bad session")

func (a *Auth) verify(tok string) error {
	p, sig, ok := strings.Cut(tok, ".")
	if !ok {
		return errBadSession
	}
	got, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil || !hmac.Equal(got, a.mac(p)) {
		return errBadSession
	}
	payload, err := base64.RawURLEncoding.DecodeString(p)
	if err != nil || len(payload) != 24 {
		return errBadSession
	}
	if a.now().Unix() >= int64(binary.BigEndian.Uint64(payload)) {
		return errBadSession
	}
	return nil
}

func (a *Auth) Authenticated(r *http.Request) bool {
	c, err := r.Cookie(cookieName)
	return err == nil && a.verify(c.Value) == nil
}

type ctxKey struct{}

// Require rejects unauthenticated requests with 401, and state-changing
// requests that lack the X-ISV header (a custom header cannot be sent
// cross-site without a CORS preflight, which we never grant).
func (a *Auth) Require(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !a.Authenticated(r) {
			writeError(w, http.StatusUnauthorized, "login required")
			return
		}
		if !csrfOK(r) {
			writeError(w, http.StatusForbidden, "missing X-ISV header")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, true)))
	})
}

func csrfOK(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	}
	return r.Header.Get("X-ISV") == "1"
}

// HashPassword is used by the hash-password subcommand.
func HashPassword(pw string) (string, error) {
	h, err := bcrypt.GenerateFromPassword([]byte(pw), 12)
	return string(h), err
}
