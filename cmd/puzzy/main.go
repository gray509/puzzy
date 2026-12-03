package main

import (
	"database/sql"
	"log"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/gray509/puzzy/internal/api"
	"github.com/gray509/puzzy/internal/config"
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
	db, err := sql.Open("sqlite", cfg.DBPath)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	a := api.New(db)
	mux := chi.NewRouter()
	mux.MethodFunc("GET", "/api/health", a.Health)
	mux.Handle("/metrics", promhttp.Handler())
	log.Printf("config: addr=%q dbPath=%q", cfg.Port, cfg.DBPath)
	err = http.ListenAndServe(cfg.Port, mux)
	if err != nil {
		log.Fatal("Server failed ...", err)
	}

}
