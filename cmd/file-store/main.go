package main

import (
	"log"

	"vyshbuild/internal/server"
	"vyshbuild/internal/store"
)

func main() {
	s, err := store.New(server.Env("DATA_DIR", "data/submissions"))
	if err != nil {
		log.Fatal(err)
	}
	server.Run("file-store", server.Env("LISTEN_ADDR", ":8081"), s.Handler())
}
