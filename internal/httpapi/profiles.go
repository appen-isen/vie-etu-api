package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"appen/vie-etu-api/internal/identity"
	"appen/vie-etu-api/internal/profiles"
)

const (
	getMe        = "GET /v1/me"
	updateMe     = "PATCH /v1/me"
	deleteMe     = "DELETE /v1/me"
	deactivateMe = "POST /v1/me/deactivation"
	campuses     = "GET /v1/campuses"
	students     = "GET /v1/students"
	getStudent   = "GET /v1/students/{id}"
)

func registerProfiles(mux *http.ServeMux, db Database, pilot bool) {
	for _, pattern := range []string{getMe, updateMe, deleteMe, deactivateMe, campuses, students, getStudent} {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			result, err := serveProfile(db, w, r, pilot)
			switch {
			case err != nil:
				writeAPIError(w, err)
			case result == nil:
				w.Header().Set("Cache-Control", "no-store")
				w.WriteHeader(http.StatusNoContent)
			default:
				writeStatus(w, http.StatusOK, result)
			}
		})
	}
}

func serveProfile(db Database, w http.ResponseWriter, r *http.Request, pilot bool) (any, error) {
	scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || len(r.Header.Values("Authorization")) != 1 {
		return nil, identity.ErrInvalidProof
	}
	hash, err := identity.AccessHash(token)
	if err != nil {
		return nil, err
	}

	var binding []byte
	if values := r.Header.Values("X-Studysen-Context"); len(values) > 0 {
		if !pilot || len(values) != 1 || (r.Pattern != getMe && r.Pattern != updateMe && r.Pattern != campuses) {
			return nil, identity.ErrInvalidProof
		}
		binding, err = identity.AccessHash(values[0])
		if err != nil {
			return nil, err
		}
	}
	in := profileInput{pattern: r.Pattern, requestID: w.Header().Get("X-Request-ID")}
	if err := in.read(w, r); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	var result any
	var refusal error
	err = pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		var s identity.Session
		var err error
		if binding != nil {
			s, err = identity.AuthenticateContinuation(ctx, tx, hash, binding)
		} else {
			s, err = identity.Authenticate(ctx, tx, hash)
		}
		if err != nil {
			return err
		}
		if r.Pattern == updateMe || r.Pattern == students || r.Pattern == getStudent {
			if err := profiles.TakeQuota(ctx, tx, s.UserID); err != nil {
				return err
			}
		}
		result, err = in.apply(ctx, tx, s)
		if errors.Is(err, profiles.ErrTaken) || errors.Is(err, profiles.ErrAffiliation) ||
			errors.Is(err, profiles.ErrNotFound) || errors.Is(err, profiles.ErrIncomplete) ||
			errors.Is(err, profiles.ErrOnboarding) || errors.Is(err, profiles.ErrVerification) || errors.Is(err, profiles.ErrSessionRequired) {
			refusal = err
			return nil
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return result, refusal
}

type profileInput struct {
	pattern, requestID string
	change             profiles.Change
	filter             profiles.Filter
}

func (in *profileInput) read(w http.ResponseWriter, r *http.Request) error {
	// Ne pas garder un verrou pendant la lecture du corps d'un client lent.
	if r.Pattern != students && r.URL.RawQuery != "" {
		return profiles.ErrInvalid
	}
	var err error
	switch r.Pattern {
	case updateMe:
		err = decodeObject(w, r, map[string]any{
			"pseudonym": &in.change.Pseudonym, "first_name": &in.change.FirstName, "last_name": &in.change.LastName,
			"avatar": &in.change.Avatar, "bio": &in.change.Bio, "visible": &in.change.Visible,
			"show_name": &in.change.ShowName, "show_promotion": &in.change.ShowPromotion,
			"campus_id": &in.change.CampusID, "promotion_id": &in.change.PromotionID,
		})
		if err == nil {
			err = in.change.Validate()
		}
	case deactivateMe, deleteMe:
		var confirmed bool
		if decodeObject(w, r, map[string]any{"confirm": &confirmed}) != nil || !confirmed {
			return profiles.ErrInvalid
		}
	default:
		if r.ContentLength != 0 || len(r.TransferEncoding) > 0 {
			return profiles.ErrInvalid
		}
		if r.Pattern == students || r.Pattern == getStudent {
			in.filter, err = parseFilter(r)
		}
	}
	return err
}

func (in profileInput) apply(ctx context.Context, tx pgx.Tx, s identity.Session) (any, error) {
	switch in.pattern {
	case getMe:
		return profiles.Me(ctx, tx, s.UserID)
	case updateMe:
		// Le point de sauvegarde annule toute édition refusée tout en
		// comptabilisant les collisions dans le quota de la transaction.
		var p profiles.Profile
		err := pgx.BeginFunc(ctx, tx, func(edit pgx.Tx) error {
			var err error
			p, err = profiles.Update(ctx, edit, s, in.requestID, in.change)
			return err
		})
		return p, err
	case deleteMe, deactivateMe:
		return nil, s.CloseAccount(ctx, tx, in.pattern == deleteMe, in.requestID)
	case campuses:
		items, err := profiles.Campuses(ctx, tx)
		return map[string]any{"items": items}, err
	case students, getStudent:
		page, err := profiles.Directory(ctx, tx, s.UserID, in.filter)
		if err != nil {
			return nil, err
		}
		if in.pattern == getStudent {
			return page.Items[0], nil
		}
		return page, nil
	default:
		return nil, profiles.ErrInvalid
	}
}

func parseFilter(r *http.Request) (profiles.Filter, error) {
	f := profiles.Filter{ID: r.PathValue("id"), Limit: 20}
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return f, profiles.ErrInvalid
	}
	for key, v := range values {
		if len(v) != 1 || v[0] == "" {
			return f, profiles.ErrInvalid
		}
		switch key {
		case "limit":
			f.Limit, err = strconv.Atoi(v[0])
			if err != nil {
				return f, profiles.ErrInvalid
			}
		case "cursor":
			f.Cursor = v[0]
		case "q":
			f.Prefix = v[0]
		default:
			return f, profiles.ErrInvalid
		}
	}
	return f, f.Validate()
}
