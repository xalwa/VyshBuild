package server

import (
	"log"
	"net/http"
	"os"
	"time"

	"vyshbuild/internal/api"
)

func Env(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func Health(mux *http.ServeMux, name string) {
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		api.JSON(w, http.StatusOK, map[string]string{"service": name, "status": "ok"})
	})
}

func Run(name, address string, handler http.Handler) {
	s := &http.Server{
		Addr:              address,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	log.Printf("%s: %s", name, address)
	log.Fatal(s.ListenAndServe())
}
