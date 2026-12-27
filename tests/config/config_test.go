// Tests black-box : package externe, seule l'API publique de config est testee.
package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"appen/vie-etu-api/internal/config"
)

// cleanEnv garantit un environnement hermetique : les variables du shell
// de l'utilisateur ne peuvent pas influencer les tests.
func cleanEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{"APP_ENV", "DATABASE_URL", "HTTP_PORT"} {
		if err := os.Unsetenv(key); err != nil {
			t.Fatalf("Unsetenv(%s): %v", key, err)
		}
	}
}

func writeEnvFile(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, ".env.dev"), []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile(.env.dev): %v", err)
	}
}

func TestLoad_DevWhenFilePresent(t *testing.T) {
	cleanEnv(t)
	dir := t.TempDir()
	writeEnvFile(t, dir, "DATABASE_URL=postgres://dev:dev@localhost:5432/vieetu\n")
	t.Chdir(dir)

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Env != "dev" {
		t.Errorf("Env = %q, want dev", cfg.Env)
	}
	if cfg.DatabaseURL != "postgres://dev:dev@localhost:5432/vieetu" {
		t.Errorf("DatabaseURL = %q", cfg.DatabaseURL)
	}
	if cfg.HTTPPort != "8080" {
		t.Errorf("HTTPPort = %q, want default 8080", cfg.HTTPPort)
	}
}

func TestLoad_ProdWhenNoFile(t *testing.T) {
	cleanEnv(t)
	t.Chdir(t.TempDir()) // repertoire vide : aucun .env.dev
	t.Setenv("DATABASE_URL", "postgres://prod:secret@db.internal:5432/app")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Env != "production" {
		t.Errorf("Env = %q, want production", cfg.Env)
	}
	if cfg.DatabaseURL != "postgres://prod:secret@db.internal:5432/app" {
		t.Errorf("DatabaseURL = %q", cfg.DatabaseURL)
	}
}

func TestLoad_ProdExplicitIgnoresFile(t *testing.T) {
	cleanEnv(t)
	dir := t.TempDir()
	writeEnvFile(t, dir, "DATABASE_URL=postgres://dev:dev@localhost:5432/vieetu\n")
	t.Chdir(dir)
	t.Setenv("APP_ENV", "production")
	t.Setenv("DATABASE_URL", "postgres://prod:secret@db.internal:5432/app")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Env != "production" {
		t.Errorf("Env = %q, want production", cfg.Env)
	}
	// le fichier ne doit jamais etre lu en prod explicite
	if cfg.DatabaseURL != "postgres://prod:secret@db.internal:5432/app" {
		t.Errorf("DatabaseURL = %q, want valeur env reelle (fichier ignore)", cfg.DatabaseURL)
	}
}

func TestLoad_DevExplicitWithoutFileFails(t *testing.T) {
	cleanEnv(t)
	t.Chdir(t.TempDir())
	t.Setenv("APP_ENV", "dev")

	if _, err := config.Load(); err == nil {
		t.Fatal("Load: erreur attendue quand APP_ENV=dev sans .env.dev")
	}
}

func TestLoad_MissingDatabaseURL(t *testing.T) {
	cleanEnv(t)
	t.Chdir(t.TempDir()) // prod implicite, aucune variable

	if _, err := config.Load(); err == nil {
		t.Fatal("Load: erreur attendue sans DATABASE_URL")
	}
}

func TestLoad_InvalidEnvFile(t *testing.T) {
	cleanEnv(t)
	dir := t.TempDir()
	writeEnvFile(t, dir, "LIGNE INVALIDE SANS EGAL\n")
	t.Chdir(dir)

	if _, err := config.Load(); err == nil {
		t.Fatal("Load: erreur attendue pour un .env.dev mal forme")
	}
}
