// Package config charge la configuration de l'application
// avec un split dev/prod : fichier .env.dev en local,
// variables d'environnement reelles en production.
package config

import (
	"errors"
	"fmt"
	"os"

	"github.com/joho/godotenv"
)

const envFileDev = ".env.dev"

// Config regroupe la configuration de l'application.
type Config struct {
	Env         string // "dev" ou "production"
	DatabaseURL string
	HTTPPort    string
}

// Load construit la configuration depuis l'environnement.
//
// Split dev/prod :
//   - APP_ENV=production (ou absent sans .env.dev) : seules les variables
//     d'environnement reelles injectees par la plateforme sont lues.
//   - .env.dev present et APP_ENV non renseigne : le fichier est charge
//     (godotenv n'ecrase jamais une variable deja presente) et Env="dev".
//   - APP_ENV=dev explicite : .env.dev est obligatoire, erreur sinon.
//
// Un APP_ENV=production explicite ne lit jamais de fichier, meme si .env.dev existe.
func Load() (Config, error) {
	env := os.Getenv("APP_ENV")

	switch env {
	case "production":
		// rien a charger : variables reelles uniquement
	case "dev":
		if err := godotenv.Load(envFileDev); err != nil {
			return Config{}, fmt.Errorf("APP_ENV=dev mais %s illisible: %w", envFileDev, err)
		}
	default:
		// APP_ENV absent : la presence de .env.dev decide
		err := godotenv.Load(envFileDev)
		switch {
		case err == nil:
			env = "dev"
		case errors.Is(err, os.ErrNotExist):
			env = "production"
		default:
			return Config{}, fmt.Errorf("lecture %s: %w", envFileDev, err)
		}
	}

	cfg := Config{
		Env:         env,
		DatabaseURL: os.Getenv("DATABASE_URL"),
		HTTPPort:    os.Getenv("HTTP_PORT"),
	}
	if cfg.DatabaseURL == "" {
		return Config{}, errors.New("DATABASE_URL manquant (env=" + env + ")")
	}
	if cfg.HTTPPort == "" {
		cfg.HTTPPort = "8080"
	}
	return cfg, nil
}
