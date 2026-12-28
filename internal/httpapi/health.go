// Package httpapi regroupe les handlers HTTP de l'API.
package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"time"
)

// Pinger vérifie la disponibilité de PostgreSQL dans le délai de la requête.
type Pinger interface {
	Ping(ctx context.Context) error
}

func live(w http.ResponseWriter, _ *http.Request) {
	writeStatus(w, http.StatusOK, map[string]string{"status": "ok"})
}

// HealthHandler conserve le contrat historique de disponibilité de l'API.
func HealthHandler(db Pinger, env string) http.HandlerFunc {
	if env == "dev" {
		env = "developpement"
	}
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()

		status, code := "ok", http.StatusOK
		if err := db.Ping(ctx); err != nil {
			status, code = "db_unreachable", http.StatusServiceUnavailable
		}
		writeStatus(w, code, map[string]string{"status": status, "environnement": env})
	}
}

func writeStatus(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		logWriteError(w)
	}
}
