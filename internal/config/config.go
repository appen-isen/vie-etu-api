// Package config valide la configuration initiale de l'API.
package config

import (
	"errors"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
)

// Config contient uniquement les paramètres nécessaires au processus HTTP.
type Config struct {
	Email       *Email
	Env         string
	DatabaseURL string
	HTTPPort    string
}

// Load exige un environnement explicite. En développement, les variables du
// processus priment sur .env sans importer ses valeurs dans le processus.
func Load() (Config, error) {
	env := os.Getenv("APP_ENV")
	var file map[string]string
	switch env {
	case "dev":
		values, err := godotenv.Read(".env")
		if err != nil {
			return Config{}, errors.New(".env absent, illisible ou invalide")
		}
		file = values
	case "production":
		// L'environnement injecté est la seule source autorisée.
	default:
		return Config{}, errors.New("APP_ENV doit valoir dev ou production")
	}

	value := func(key, fallback string) string {
		if v, ok := os.LookupEnv(key); ok {
			return v
		}
		if v, ok := file[key]; ok {
			return v
		}
		return fallback
	}
	cfg := Config{Env: env, DatabaseURL: value("DATABASE_URL", ""), HTTPPort: value("HTTP_PORT", "8080")}
	port, err := strconv.ParseUint(cfg.HTTPPort, 10, 16)
	if err != nil || port == 0 {
		return Config{}, errors.New("HTTP_PORT doit être compris entre 1 et 65535")
	}
	if err := validateDatabaseURL(cfg.DatabaseURL, env); err != nil {
		return Config{}, err
	}
	cfg.Email, err = loadEmail(env, file)
	if err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func validateDatabaseURL(raw, env string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") ||
		u.Hostname() == "" || u.User.Username() == "" || strings.Trim(u.Path, "/") == "" || u.Fragment != "" {
		return errors.New("DATABASE_URL PostgreSQL absente ou invalide")
	}
	// Interdire notamment les paramètres host et user qui remplaceraient
	// silencieusement les champs de l'URL dans pgx.
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil || len(query) > 1 || (len(query) == 1 && len(query["sslmode"]) != 1) {
		return errors.New("paramètres DATABASE_URL invalides")
	}
	mode := query.Get("sslmode")
	if env == "production" && mode != "verify-full" {
		return errors.New("DATABASE_URL exige sslmode=verify-full en production")
	}
	if env == "dev" {
		switch u.Hostname() {
		case "127.0.0.1", "localhost", "::1":
		default:
			return errors.New("PostgreSQL doit être local en développement")
		}
		if len(query) > 0 && mode != "disable" && mode != "verify-full" {
			return errors.New("sslmode de développement invalide")
		}
	}
	return nil
}
