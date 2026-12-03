package api

import (
	"database/sql"
	"net/http"
	"time"

	"github.com/gray509/puzzy/internal/httpx"
)

type API struct {
	db        *sql.DB
	startedAt time.Time
}

func New(db *sql.DB) *API {
	return &API{
		db:        db,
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
		httpx.RespondWithJSON(w, http.StatusServiceUnavailable, httpx.ApiError{
			Ok: false,
			Error: httpx.ErrorInfo{
				Code: http.StatusServiceUnavailable,
				Msg:  "db unreachable",
			},
		})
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
