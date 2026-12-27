package httpapi

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"appen/vie-etu-api/internal/identity"
)

// registerSession monte des routes métier réservées aux sessions : la
// continuation IAM reste limitée à l'onboarding et aux référentiels
// personnels. read valide le corps avant de réserver une connexion ;
// dispatch s'exécute dans la transaction qui a authentifié la session.
func registerSession[T any](mux *http.ServeMux, db Database, patterns []string,
	read func(http.ResponseWriter, *http.Request) (T, error),
	dispatch func(context.Context, pgx.Tx, *http.Request, identity.Session, T) (any, int, error)) {
	for _, pattern := range patterns {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			result, status, err := serveSession(db, w, r, read, dispatch)
			switch {
			case err != nil:
				writeAPIError(w, err)
			case status == http.StatusNoContent:
				w.Header().Set("Cache-Control", "no-store")
				w.WriteHeader(http.StatusNoContent)
			default:
				writeStatus(w, status, result)
			}
		})
	}
}

func serveSession[T any](db Database, w http.ResponseWriter, r *http.Request,
	read func(http.ResponseWriter, *http.Request) (T, error),
	dispatch func(context.Context, pgx.Tx, *http.Request, identity.Session, T) (any, int, error)) (any, int, error) {
	scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || len(r.Header.Values("Authorization")) != 1 ||
		len(r.Header.Values("X-Studysen-Context")) > 0 {
		return nil, 0, identity.ErrInvalidProof
	}
	hash, err := identity.AccessHash(token)
	if err != nil {
		return nil, 0, err
	}
	in, err := read(w, r)
	if err != nil {
		return nil, 0, err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	var result any
	var status int
	err = pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		s, err := identity.Authenticate(ctx, tx, hash)
		if err != nil {
			return err
		}
		result, status, err = dispatch(ctx, tx, r, s, in)
		return err
	})
	if err != nil {
		return nil, 0, err
	}
	return result, status, nil
}
