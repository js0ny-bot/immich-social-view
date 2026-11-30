package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestAuthPlainAndHash(t *testing.T) {
	h, err := HashPassword("s3cret")
	if err != nil {
		t.Fatal(err)
	}
	for name, a := range map[string]*Auth{
		"plain": NewAuth("s3cret", "", []byte("k"), time.Hour, false),
		"hash":  NewAuth("", h, []byte("k"), time.Hour, false),
	} {
		if !a.checkPassword("s3cret") || a.checkPassword("wrong") || a.checkPassword("") {
			t.Errorf("%s: password check broken", name)
		}
	}
}

func TestSessionCookie(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	a := NewAuth("pw", "", []byte("key"), time.Hour, true)
	a.now = func() time.Time { return now }
	rec := httptest.NewRecorder()
	if !a.Login(rec, "pw") {
		t.Fatal("login failed")
	}
	c := rec.Result().Cookies()[0]
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode {
		t.Fatalf("cookie flags: %+v", c)
	}
	req := httptest.NewRequest("GET", "/", nil)
	req.AddCookie(c)
	if !a.Authenticated(req) {
		t.Fatal("fresh session rejected")
	}
	// Tampered signature
	bad := httptest.NewRequest("GET", "/", nil)
	bad.AddCookie(&http.Cookie{Name: cookieName, Value: c.Value[:len(c.Value)-2] + "AA"})
	if a.Authenticated(bad) {
		t.Fatal("tampered cookie accepted")
	}
	// Other key
	b := NewAuth("pw", "", []byte("other"), time.Hour, true)
	if b.Authenticated(req) {
		t.Fatal("cookie valid under a different key")
	}
	// Expiry
	now = now.Add(2 * time.Hour)
	if a.Authenticated(req) {
		t.Fatal("expired session accepted")
	}
}

func TestRequireCSRFHeader(t *testing.T) {
	a := NewAuth("pw", "", []byte("key"), time.Hour, false)
	rec := httptest.NewRecorder()
	a.Login(rec, "pw")
	c := rec.Result().Cookies()[0]
	h := a.Require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	for _, tc := range []struct {
		method string
		header bool
		cookie bool
		want   int
	}{
		{"GET", false, true, 204},
		{"GET", false, false, 401},
		{"POST", false, true, 403},
		{"POST", true, true, 204},
		{"DELETE", false, true, 403},
	} {
		req := httptest.NewRequest(tc.method, "/api/x", nil)
		if tc.cookie {
			req.AddCookie(c)
		}
		if tc.header {
			req.Header.Set("X-ISV", "1")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("%+v: got %d", tc, rec.Code)
		}
	}
}
