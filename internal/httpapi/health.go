// Package httpapi contient les handlers HTTP de l'API.
package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"time"
)

// Pinger permet de tester /health sans vraie base de donnees.
// *pgxpool.Pool l'implemente nativement.
type Pinger interface {
	Ping(ctx context.Context) error
}

// envLabel traduit le code technique (dev/production) en libelle lisible.
func envLabel(env string) string {
	switch env {
	case "dev":
		return "developpement"
	default:
		return env
	}
}

// HealthHandler repond 200 {"status":"ok","environnement":"developpement"}
// si la base est joignable, 503 {"status":"db_unreachable",...} sinon.
//
//	@Summary		Sante de l'API
//	@Description	Verifie que l'API repond et que la base de donnees est joignable
//	@Tags			health
//	@Produce		json
//	@Success		200	{object}	map[string]string	"status: ok, environnement: developpement|production"
//	@Failure		503	{object}	map[string]string	"status: db_unreachable"
//	@Router			/health [get]
func HealthHandler(db Pinger, env string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()

		status := "ok"
		code := http.StatusOK
		if err := db.Ping(ctx); err != nil {
			status = "db_unreachable"
			code = http.StatusServiceUnavailable
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"status":        status,
			"environnement": envLabel(env),
		})
	}
}
