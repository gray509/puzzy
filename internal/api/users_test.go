package api

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/gray509/puzzy/internal/sql/sqlite"

	_ "modernc.org/sqlite"
)

// newTestAPI opens a fresh SQLite database in a temp dir, migrates it via
// the production path (no test-only schema drift), and returns an API
// bound to it.
func newTestAPI(t *testing.T) *API {
	t.Helper()
	d, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := sqlite.Migrate(d); err != nil {
		t.Fatal("migrate: ", err)
	}
	return New(d, testJWTSecret)
}

func postUser(a *API, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/users", strings.NewReader(body))
	rec := httptest.NewRecorder()
	a.CreateUser(rec, req)
	return rec
}

func TestCreateUser(t *testing.T) {
	a := newTestAPI(t)

	t.Run("201 on valid registration", func(t *testing.T) {
		rec := postUser(a, `{"username":"happyuser","password":"correcthorse"}`)
		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		// Exact key set: proves no password_hash or is_admin leaks.
		for _, k := range []string{"id", "username", "createdAt"} {
			if _, ok := body[k]; !ok {
				t.Errorf("missing key %q in %v", k, body)
			}
		}
		if len(body) != 3 {
			t.Errorf("response has %d keys, want exactly 3: %v", len(body), body)
		}
		id, _ := body["id"].(string)
		if _, err := uuid.Parse(id); err != nil {
			t.Errorf("id %q is not a UUID: %v", id, err)
		}
		if body["username"] != "happyuser" {
			t.Errorf("username = %v", body["username"])
		}
	})

	t.Run("409 on duplicate, case-insensitive", func(t *testing.T) {
		if rec := postUser(a, `{"username":"alice","password":"correcthorse"}`); rec.Code != http.StatusCreated {
			t.Fatalf("first insert status = %d, body = %s", rec.Code, rec.Body)
		}
		rec := postUser(a, `{"username":"Alice","password":"correcthorse"}`)
		if rec.Code != http.StatusConflict {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
		}
		var env struct {
			Ok    bool `json:"ok"`
			Error struct {
				Code int    `json:"code"`
				Msg  string `json:"msg"`
			} `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatal(err)
		}
		if env.Ok || env.Error.Code != http.StatusConflict || env.Error.Msg == "" {
			t.Errorf("bad error envelope: %+v", env)
		}
	})

	t.Run("400 on invalid username", func(t *testing.T) {
		for _, name := range []string{"ab", "has space!", "way_too_long_username_here"} {
			rec := postUser(a, `{"username":"`+name+`","password":"correcthorse"}`)
			if rec.Code != http.StatusBadRequest {
				t.Errorf("username %q: status = %d, want 400", name, rec.Code)
			}
		}
	})

	t.Run("400 on short password", func(t *testing.T) {
		rec := postUser(a, `{"username":"shortpw","password":"short"}`)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec.Code)
		}
	})

	t.Run("400 on malformed JSON", func(t *testing.T) {
		rec := postUser(a, `{username: missing-quotes}`)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec.Code)
		}
	})
}
