package api

import (
	"encoding/json"
	"net/http"
	"regexp"

	"github.com/google/uuid"
	"github.com/gray509/puzzy/internal/auth"
	"github.com/gray509/puzzy/internal/httpx"
	"github.com/gray509/puzzy/internal/sql/sqlite"
	sqlitegen "github.com/gray509/puzzy/internal/sql/sqlite/gen"
)

// spec §7: username ^[a-zA-Z0-9_]{3,20}$
var usernameRE = regexp.MustCompile(`^[a-zA-Z0-9_]{3,20}$`)

type createUserRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// userResponse deliberately excludes password_hash: the sqlc model
// carries it, but an argon2 string must never leave the server.
// is_admin is absent for the same reason — self-registration can
// never grant admin, by omission.
type userResponse struct {
	ID        string `json:"id"`
	Username  string `json:"username"`
	CreatedAt string `json:"createdAt"`
}

func (a *API) CreateUser(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)

	var params createUserRequest
	if err := json.NewDecoder(r.Body).Decode(&params); err != nil {
		httpx.RespondWithError(w, http.StatusBadRequest, "request body must be valid JSON")
		return
	}
	if !usernameRE.MatchString(params.Username) {
		httpx.RespondWithError(w, http.StatusBadRequest, "username must be 3-20 characters: letters, digits, or underscore")
		return
	}
	if len(params.Password) < 8 {
		httpx.RespondWithError(w, http.StatusBadRequest, "password must be at least 8 characters")
		return
	}

	// argon2id is expensive by design — only paid after validation
	// passes, so garbage input can't burn CPU.
	hash, err := auth.Hash(params.Password)
	if err != nil {
		httpx.InternalError(w, "hash password", err)
		return
	}

	u, err := a.q.CreateUser(r.Context(), sqlitegen.CreateUserParams{
		ID:           uuid.NewString(),
		Username:     params.Username,
		PasswordHash: hash,
		IsAdmin:      0,
	})
	if err != nil {
		if sqlite.IsUniqueViolation(err) {
			// COLLATE NOCASE makes this case-insensitive: "Alice"
			// collides with "alice". The constraint is the atomic
			// check — no SELECT-then-INSERT race.
			httpx.RespondWithError(w, http.StatusConflict, "username is already taken")
			return
		}
		httpx.InternalError(w, "create user", err)
		return
	}

	httpx.RespondWithJSON(w, http.StatusCreated, userResponse{
		ID:        u.ID,
		Username:  u.Username,
		CreatedAt: u.CreatedAt,
	})
}
