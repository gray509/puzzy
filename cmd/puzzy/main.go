package main

import (
	"database/sql"
	"log"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/gray509/puzzy/internal/api"
	"github.com/gray509/puzzy/internal/config"
	"github.com/gray509/puzzy/internal/sql/sqlite"
	"github.com/joho/godotenv"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	_ "modernc.org/sqlite"
)

func main() {
	// Load .env if present; real environment variables take precedence.
	// A missing .env is not an error (e.g. production), so we just log it.
	if err := godotenv.Load(); err != nil {
		log.Println("no .env file found, using process environment only")
	}
	cfg := config.Load()
	if cfg.JWTSecret == "" {
		log.Fatal("PUZZY_JWT_SECRET is not set: generate one (openssl rand -hex 32) and add it to .env")
	}
	db, err := sql.Open("sqlite", cfg.DBPath)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	if err := sqlite.Migrate(db); err != nil {
		log.Fatal("migrate: ", err)
	}
	a := api.New(db, cfg.JWTSecret)
	mux := chi.NewRouter()
	mux.MethodFunc("GET", "/api/health", a.Health)
	mux.MethodFunc("POST", "/api/users", a.CreateUser)
	mux.MethodFunc("POST", "/api/login", a.Login)
	mux.MethodFunc("GET", "/api/games/wordle/daily", a.RequireAuth(a.WordleDaily))
	mux.MethodFunc("POST", "/api/games/wordle/guess", a.RequireAuth(a.WordleGuess))
	mux.MethodFunc("GET", "/api/games/wordle/challenge", a.RequireAuth(a.WordleChallenge))
	mux.MethodFunc("GET", "/api/stats/wordle", a.RequireAuth(a.WordleStats))
	mux.Handle("/metrics", promhttp.Handler())
	log.Printf("config: addr=%q dbPath=%q", cfg.Port, cfg.DBPath)
	err = http.ListenAndServe(cfg.Port, mux)
	if err != nil {
		log.Fatal("Server failed ...", err)
	}

}
