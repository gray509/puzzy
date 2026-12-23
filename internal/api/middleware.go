package api

import (
	"context"
	"net/http"

	"github.com/google/uuid"
	"github.com/gray509/puzzy/internal/auth"
	"github.com/gray509/puzzy/internal/httpx"
)

// ctxKey is unexported so context values from this package can never
// collide with values from another.
type ctxKey int

const userIDKey ctxKey = iota

// RequireAuth wraps a handler behind Bearer-token authentication
// (WORDLE_SPEC §9: every wordle endpoint requires auth). CSRF checks do
// not apply to Bearer-token routes — cross-site requests cannot attach
// an Authorization header the way they can attach cookies.
func (a *API) RequireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, err := auth.GetBearerToken(r.Header)
		if err != nil {
			httpx.RespondWithError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		uid, err := auth.ValidateJWT(token, a.jwtSecret)
		if err != nil {
			httpx.RespondWithError(w, http.StatusUnauthorized, "invalid or expired token")
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), userIDKey, uid)))
	}
}

func userIDFrom(ctx context.Context) uuid.UUID {
	uid, _ := ctx.Value(userIDKey).(uuid.UUID)
	return uid
}
