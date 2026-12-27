package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"appen/vie-etu-api/internal/identity"
	"appen/vie-etu-api/internal/profiles"
)

const (
	createSession = "POST /v1/auth/sessions"
	renewSession  = "POST /v1/auth/sessions/refresh"
	listSessions  = "GET /v1/me/sessions"
	revokeAll     = "DELETE /v1/me/sessions"
	revokeSession = "DELETE /v1/me/sessions/{id}"
)

// registerAuth monte la finalisation, le renouvellement et la gestion des
// sessions. Elles n'existent que si l'IAM par courriel est configurée.
func registerAuth(mux *http.ServeMux, db Database) {
	mux.HandleFunc(createSession, func(w http.ResponseWriter, r *http.Request) {
		pair, err := finalize(db, w, r)
		if err != nil {
			writeAPIError(w, err)
			return
		}
		writeStatus(w, http.StatusCreated, pair)
	})
	mux.HandleFunc(renewSession, func(w http.ResponseWriter, r *http.Request) {
		pair, err := refresh(db, w, r)
		if err != nil {
			writeAPIError(w, err)
			return
		}
		writeStatus(w, http.StatusOK, pair)
	})
	registerSession(mux, db, []string{listSessions, revokeAll, revokeSession}, readSessionInput, dispatchSessions)
}

// finalize exige la continuation et le secret de l'appareil initiateur,
// comme l'onboarding, puis un profil complété.
func finalize(db Database, w http.ResponseWriter, r *http.Request) (identity.TokenPair, error) {
	var pair identity.TokenPair
	scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	contexts := r.Header.Values("X-Studysen-Context")
	if !ok || !strings.EqualFold(scheme, "Bearer") || len(r.Header.Values("Authorization")) != 1 || len(contexts) != 1 {
		return pair, identity.ErrInvalidProof
	}
	hash, err := identity.AccessHash(token)
	if err != nil {
		return pair, err
	}
	binding, err := identity.AccessHash(contexts[0])
	if err != nil {
		return pair, err
	}
	if r.ContentLength != 0 || len(r.TransferEncoding) > 0 || r.URL.RawQuery != "" {
		return pair, errRequestBody
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	err = pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		s, err := identity.AuthenticateContinuation(ctx, tx, hash, binding)
		if err != nil {
			return err
		}
		me, err := profiles.Me(ctx, tx, s.UserID)
		if err != nil {
			return err
		}
		if me.OnboardingRequired {
			return profiles.ErrOnboarding
		}
		pair, err = s.Finalize(ctx, tx, hash, w.Header().Get("X-Request-ID"))
		return err
	})
	return pair, err
}

// refresh valide la transaction même sur un refus : la détection d'un rejeu
// révoque la famille et doit persister.
func refresh(db Database, w http.ResponseWriter, r *http.Request) (identity.TokenPair, error) {
	var pair identity.TokenPair
	if len(r.Header.Values("Authorization")) > 0 || len(r.Header.Values("X-Studysen-Context")) > 0 || r.URL.RawQuery != "" {
		return pair, errRequestBody
	}
	var token string
	if err := decodeObject(w, r, map[string]any{"refresh_token": &token}); err != nil {
		return pair, err
	}
	hash, err := identity.AccessHash(token)
	if err != nil {
		return pair, err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	var refusal error
	err = pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		var err error
		pair, err = identity.Refresh(ctx, tx, hash, w.Header().Get("X-Request-ID"))
		if errors.Is(err, identity.ErrInvalidProof) {
			refusal = err
			return nil
		}
		return err
	})
	if err != nil {
		return identity.TokenPair{}, err
	}
	if refusal != nil {
		return identity.TokenPair{}, refusal
	}
	return pair, nil
}

// sessionInput ne porte que l'identifiant de requête : les routes de gestion
// n'acceptent ni corps ni paramètre.
type sessionInput struct{ requestID string }

func readSessionInput(w http.ResponseWriter, r *http.Request) (sessionInput, error) {
	in := sessionInput{requestID: w.Header().Get("X-Request-ID")}
	if r.Pattern == revokeSession && !pathID.MatchString(r.PathValue("id")) {
		return in, errRequestBody
	}
	if r.ContentLength != 0 || len(r.TransferEncoding) > 0 || r.URL.RawQuery != "" {
		return in, errRequestBody
	}
	return in, nil
}

func dispatchSessions(ctx context.Context, tx pgx.Tx, r *http.Request, s identity.Session, in sessionInput) (any, int, error) {
	switch r.Pattern {
	case listSessions:
		result, err := items(s.Sessions(ctx, tx))
		return result, http.StatusOK, err
	case revokeAll:
		return nil, http.StatusNoContent, s.RevokeAll(ctx, tx, in.requestID)
	default:
		return nil, http.StatusNoContent, s.Revoke(ctx, tx, r.PathValue("id"), in.requestID)
	}
}
