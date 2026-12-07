package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/gray509/puzzy/internal/auth"
	"github.com/gray509/puzzy/internal/httpx"
	sqlitegen "github.com/gray509/puzzy/internal/sql/sqlite/gen"
)

const (
	accessTokenTTL    = 15 * time.Minute
	refreshTokenTTL   = 7 * 24 * time.Hour
	refreshCookieName = "refresh_token"
)

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type loginResponse struct {
	Token string       `json:"token"`
	User  userResponse `json:"user"`
}

func (a *API) Login(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)

	var params loginRequest
	if err := json.NewDecoder(r.Body).Decode(&params); err != nil {
		httpx.RespondWithError(w, http.StatusBadRequest, "request body must be valid JSON")
		return
	}
	// Cheap shape checks before anything expensive. Password length is
	// deliberately NOT re-validated here: it was checked at registration.
	if !usernameRE.MatchString(params.Username) {
		httpx.RespondWithError(w, http.StatusBadRequest, "username must be 3-20 characters: letters, digits, or underscore")
		return
	}
	if params.Password == "" {
		httpx.RespondWithError(w, http.StatusBadRequest, "password is required")
		return
	}

	// username is COLLATE NOCASE, so "Alice" finds the "alice" row.
	u, err := a.q.GetUserByUsername(r.Context(), params.Username)
	if err != nil {
		// Same status and message for unknown user as for wrong password:
		if errors.Is(err, sql.ErrNoRows) {
			httpx.RespondWithError(w, http.StatusUnauthorized, "invalid username or password")
			return
		}
		httpx.InternalError(w, "get user", err)
		return
	}

	if ok, err := auth.CheckPasswordHash(params.Password, u.PasswordHash); err != nil || !ok {
		httpx.RespondWithError(w, http.StatusUnauthorized, "invalid username or password")
		return
	}

	// Access token: 15 minutes, returned in the body. The SPA keeps it in
	// memory and sends it as a Bearer header — it never needs a cookie.
	userID, err := uuid.Parse(u.ID)
	if err != nil {
		httpx.InternalError(w, "parse user id", err)
		return
	}
	token, err := auth.MakeJWT(userID, a.jwtSecret, accessTokenTTL)
	if err != nil {
		httpx.InternalError(w, "sign jwt", err)
		return
	}

	// Refresh token: random 32 bytes. Only its sha256 hash is persisted —
	// a DB leak hands out hashes, not live sessions.
	refresh, refreshHash, err := auth.MakeRefreshToken()
	if err != nil {
		httpx.InternalError(w, "make refresh token", err)
		return
	}
	expiresAt := time.Now().UTC().Add(refreshTokenTTL)
	if err := a.q.CreateSession(r.Context(), sqlitegen.CreateSessionParams{
		TokenHash: refreshHash,
		UserID:    u.ID,
		ExpiresAt: expiresAt.Format(time.RFC3339),
	}); err != nil {
		httpx.InternalError(w, "create session", err)
		return
	}

	// Secure is deliberately false until TLS (phase 3): with Secure=true a
	// browser refuses to send the cookie over local http, breaking dev.
	http.SetCookie(w, &http.Cookie{
		Name:     refreshCookieName,
		Value:    refresh,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Path:     "/",
		MaxAge:   int(refreshTokenTTL.Seconds()),
		Expires:  expiresAt,
	})

	httpx.RespondWithJSON(w, http.StatusOK, loginResponse{
		Token: token,
		User: userResponse{
			ID:        u.ID,
			Username:  u.Username,
			CreatedAt: u.CreatedAt,
		},
	})
}
