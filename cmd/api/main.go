// Point d'entree de l'API vie-etu.
//
//	@title			Vie-Etu API
//	@version		1.0
//	@description	API de vie-etu
//	@host			localhost:8080
//	@BasePath		/
package main

import (
	"context"
	"log"
	"net/http"
	"time"

	"appen/vie-etu-api/internal/config"
	"appen/vie-etu-api/internal/database"
	"appen/vie-etu-api/internal/httpapi"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	pool, err := database.NewPool(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("database: %v", err)
	}
	defer pool.Close()

	log.Printf("env=%s - connexion a la base etablie", cfg.Env)

	srv := &http.Server{
		Addr:              ":" + cfg.HTTPPort,
		Handler:           httpapi.NewMux(pool, cfg.Env),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	log.Printf("Server listening on :%s", cfg.HTTPPort)
	log.Fatal(srv.ListenAndServe())
}
