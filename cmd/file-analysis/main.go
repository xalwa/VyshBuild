package main

import (
	"log"
	"net/http"
	"time"

	"vyshbuild/internal/analysis"
	"vyshbuild/internal/server"
	"vyshbuild/internal/upstream"
)

func main() {
	client := &http.Client{Timeout: 10 * time.Second}
	store := upstream.New("File Store", server.Env("STORE_URL", "http://localhost:8081"), client)
	service, err := analysis.New(server.Env("DATA_DIR", "data/reports"), store)
	if err != nil {
		log.Fatal(err)
	}
	server.Run("file-analysis", server.Env("LISTEN_ADDR", ":8082"), service.Handler())
}
