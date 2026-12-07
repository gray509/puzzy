package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gray509/puzzy/internal/auth"
)

const testJWTSecret = "test-secret"

func postLogin(a *API, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(body))
	rec := httptest.NewRecorder()
	a.Login(rec, req)
	return rec
}

func sessionCount(t *testing.T, a *API) int {
	t.Helper()
	var n int
	if err := a.db.QueryRow("SELECT COUNT(*) FROM sessions").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

type errEnvelope struct {
	Ok    bool `json:"ok"`
	Error struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	} `json:"error"`
}

func decodeEnvelope(t *testing.T, rec *httptest.ResponseRecorder) errEnvelope {
	t.Helper()
	var env errEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("bad envelope JSON: %v — body: %s", err, rec.Body)
	}
	return env
}

func TestLogin(t *testing.T) {
	a := newTestAPI(t)

	// Seed a registered user through the production handler.
	if rec := postUser(a, `{"username":"alice","password":"correcthorse"}`); rec.Code != http.StatusCreated {
		t.Fatalf("seed register failed: %d %s", rec.Code, rec.Body)
	}

	t.Run("200 with token, HttpOnly cookie, and session row", func(t *testing.T) {
		rec := postLogin(a, `{"username":"alice","password":"correcthorse"}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
		}
		var body struct {
			Token string `json:"token"`
			User  struct {
				ID        string `json:"id"`
				Username  string `json:"username"`
				CreatedAt string `json:"createdAt"`
			} `json:"user"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body.User.Username != "alice" {
			t.Errorf("username = %q", body.User.Username)
		}

		// The JWT round-trips with the same secret and carries the user id.
		uid, err := auth.ValidateJWT(body.Token, testJWTSecret)
		if err != nil {
			t.Fatalf("ValidateJWT: %v", err)
		}
		if uid.String() != body.User.ID {
			t.Errorf("token subject %v != user id %q", uid, body.User.ID)
		}

		// Cookie: name, HttpOnly, Lax, ~7 days.
		var cookie *http.Cookie
		for _, c := range rec.Result().Cookies() {
			if c.Name == refreshCookieName {
				cookie = c
			}
		}
		if cookie == nil {
			t.Fatalf("no %s cookie in Set-Cookie", refreshCookieName)
		}
		if !cookie.HttpOnly {
			t.Error("cookie is not HttpOnly")
		}
		if cookie.SameSite != http.SameSiteLaxMode {
			t.Errorf("SameSite = %v", cookie.SameSite)
		}
		if d := time.Duration(cookie.MaxAge) * time.Second; d < 6*24*time.Hour || d > 8*24*time.Hour {
			t.Errorf("MaxAge = %v, want ~7 days", d)
		}

		// Session row stores the sha256 of the cookie token, not the token.
		hash, err := auth.DeterHash(cookie.Value)
		if err != nil {
			t.Fatal(err)
		}
		var userID, expiresAt string
		err = a.db.QueryRow("SELECT user_id, expires_at FROM sessions WHERE token_hash = ?", hash).
			Scan(&userID, &expiresAt)
		if err != nil {
			t.Fatalf("session row lookup: %v", err)
		}
		if userID != body.User.ID {
			t.Errorf("session user_id = %q, want %q", userID, body.User.ID)
		}
		exp, err := time.Parse(time.RFC3339, expiresAt)
		if err != nil {
			t.Fatalf("expires_at %q is not RFC3339: %v", expiresAt, err)
		}
		if d := time.Until(exp); d < 6*24*time.Hour || d > 8*24*time.Hour {
			t.Errorf("session expires in %v, want ~7 days", d)
		}
	})

	t.Run("401 wrong password: no cookie, no session row", func(t *testing.T) {
		before := sessionCount(t, a)
		rec := postLogin(a, `{"username":"alice","password":"wrongpassword"}`)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
		}
		if got := len(rec.Result().Cookies()); got != 0 {
			t.Errorf("Set-Cookie on failed login: %d cookies", got)
		}
		if got := sessionCount(t, a); got != before {
			t.Errorf("session count = %d, want %d (no row on failure)", got, before)
		}
		if env := decodeEnvelope(t, rec); env.Error.Msg != "invalid username or password" {
			t.Errorf("msg = %q", env.Error.Msg)
		}
	})

	t.Run("401 unknown user: identical message", func(t *testing.T) {
		rec := postLogin(a, `{"username":"ghost","password":"whatever1"}`)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
		}
		if env := decodeEnvelope(t, rec); env.Error.Msg != "invalid username or password" {
			t.Errorf("msg = %q — leaks which check failed", env.Error.Msg)
		}
	})

	t.Run("400 malformed JSON", func(t *testing.T) {
		rec := postLogin(a, `{nope`)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
		}
	})
}
