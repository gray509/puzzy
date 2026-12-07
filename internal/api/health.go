package api

import (
	"database/sql"
	"net/http"
	"time"

	sqlitegen "github.com/gray509/puzzy/internal/sql/sqlite/gen"
	"github.com/gray509/puzzy/internal/httpx"
)

type API struct {
	db        *sql.DB
	q         *sqlitegen.Queries
	jwtSecret string
	startedAt time.Time
}

func New(db *sql.DB, jwtSecret string) *API {
	return &API{
		db:        db,
		q:         sqlitegen.New(db),
		jwtSecret: jwtSecret,
		startedAt: time.Now(),
	}
}

func (a *API) Health(w http.ResponseWriter, r *http.Request) {
	type Health struct {
		Ok      bool   `json:"ok"`
		Uptime  string `json:"uptime"`
		DBOk    bool   `json:"dbOk"`
		Version string `json:"version"`
	}

	if err := a.db.PingContext(r.Context()); err != nil {
		httpx.RespondWithError(w, http.StatusServiceUnavailable, "db unreachable")
		return
	}
	uptime := time.Since(a.startedAt).Round(time.Minute).String()
	httpx.RespondWithJSON(w, http.StatusOK, Health{
		Ok:      true,
		DBOk:    true,
		Version: "0.1",
		Uptime:  uptime,
	})
}
