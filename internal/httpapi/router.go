package httpapi

import (
	"context"
	"crypto/rand"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/swaggest/swgui/v5emb"

	"appen/vie-etu-api/api"
	"appen/vie-etu-api/internal/config"
)

// Database réunit les opérations du pool utilisées par les routes.
type Database interface {
	Pinger
	Begin(context.Context) (pgx.Tx, error)
}

// NewMux monte les routes et réserve la documentation au développement.
func NewMux(db Database, env string, email *config.Email) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /live", live)
	mux.HandleFunc("GET /health", HealthHandler(db, env))
	// L'IAM par courriel est active dès qu'elle est configurée : Mailpit en
	// développement, relais SMTP en production (contrôlé par config).
	iam := email != nil
	registerProfiles(mux, db, iam)
	registerClubs(mux, db)
	registerHours(mux, db)
	registerPlatform(mux, db)
	registerSocial(mux, db)
	if iam {
		registerEmail(mux, db, email)
		registerAuth(mux, db)
		if env == "dev" {
			registerDevContext(mux)
		}
	}
	if env == "dev" {
		const specPath = "/swagger/doc.json"
		mux.HandleFunc("GET "+specPath, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if _, err := io.WriteString(w, api.OpenAPI); err != nil {
				logWriteError(w)
			}
		})
		docs := v5emb.New("Studysen API", specPath, "/swagger/")
		mux.Handle("GET /swagger/", docs)
		// L'interface embarquée sert l'index à la racine du préfixe.
		mux.HandleFunc("GET /swagger/index.html", func(w http.ResponseWriter, r *http.Request) {
			r = r.Clone(r.Context())
			r.URL.Path = "/swagger/"
			docs.ServeHTTP(w, r)
		})
	}
	return accessLog(mux)
}

type statusWriter struct {
	http.ResponseWriter
	code int
}

func (w *statusWriter) WriteHeader(code int) {
	w.code = code
	w.ResponseWriter.WriteHeader(code)
}

func accessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		id := rand.Text()
		w.Header().Set("X-Request-ID", id)
		response := &statusWriter{ResponseWriter: w, code: http.StatusOK}
		next.ServeHTTP(response, r)
		// Le motif du routeur exclut les identifiants, le chemin brut et la query.
		slog.Info("requête HTTP", "request_id", id, "method", r.Method, "route", r.Pattern,
			"status", response.code, "duration_us", time.Since(start).Microseconds())
	})
}

func logWriteError(w http.ResponseWriter) {
	slog.Warn("écriture HTTP interrompue", "request_id", w.Header().Get("X-Request-ID"))
}
