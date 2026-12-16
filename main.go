package main

import (
	"net/http"
	"time"

	"vyshbuild/internal/gateway"
	"vyshbuild/internal/server"
	"vyshbuild/internal/upstream"
)

func main() {
	store := upstream.New("File Store", server.Env("STORE_URL", "http://localhost:8081"), &http.Client{Timeout: 20 * time.Second})
	analysis := upstream.New("File Analysis", server.Env("ANALYSIS_URL", "http://localhost:8082"), &http.Client{Timeout: 20 * time.Second})
	server.Run("gateway", server.Env("LISTEN_ADDR", ":8080"), gateway.New(store, analysis).Handler())
}
