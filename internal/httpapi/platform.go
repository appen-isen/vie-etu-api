package httpapi

import (
	"context"
	"net/http"

	"github.com/jackc/pgx/v5"

	"appen/vie-etu-api/internal/identity"
	"appen/vie-etu-api/internal/platform"
)

const (
	requestIntegration  = "POST /v1/club-integrations"
	myIntegrations      = "GET /v1/me/club-integrations"
	withdrawIntegration = "POST /v1/me/club-integrations/{id}/withdrawal"
	integrationQueue    = "GET /v1/admin/club-integrations"
	decideIntegration   = "POST /v1/admin/club-integrations/{id}/decision"
	deactivateClub      = "POST /v1/admin/clubs/{id}/deactivation"
	reactivateClub      = "POST /v1/admin/clubs/{id}/reactivation"
	transferAdmin       = "POST /v1/admin/transfer"
	createCampus        = "POST /v1/admin/campuses"
	createPromotion     = "POST /v1/admin/campuses/{id}/promotions"
)

func registerPlatform(mux *http.ServeMux, db Database) {
	registerSession(mux, db, []string{requestIntegration, myIntegrations, withdrawIntegration,
		integrationQueue, decideIntegration, deactivateClub, reactivateClub, transferAdmin, createCampus, createPromotion}, readPlatformInput, dispatchPlatform)
}

// platformInput porte le corps validé avant la transaction.
type platformInput struct {
	requestID   string
	status      string
	integration platform.Integration
	decision    platform.Decision
	reason      string
	successor   string
	name        string
}

func readPlatformInput(w http.ResponseWriter, r *http.Request) (platformInput, error) {
	in := platformInput{requestID: w.Header().Get("X-Request-ID"), status: "pending"}
	if r.PathValue("id") != "" && !pathID.MatchString(r.PathValue("id")) {
		return in, platform.ErrInvalid
	}
	query := r.URL.Query()
	if r.Pattern == integrationQueue {
		values, ok := query["status"]
		if len(query) > 1 || (len(query) == 1 && !ok) || len(values) > 1 {
			return in, platform.ErrInvalid
		}
		if ok {
			in.status = values[0]
		}
	} else if len(query) != 0 {
		return in, platform.ErrInvalid
	}
	var err error
	switch r.Pattern {
	case requestIntegration:
		i := &in.integration
		i.Kind = "club"
		err = decodeObject(w, r, map[string]any{"name": &i.Name, "description": &i.Description,
			"activity": &i.Activity, "kind": &i.Kind})
		if err == nil {
			err = i.Validate()
		}
	case decideIntegration:
		err = decodeObject(w, r, map[string]any{"decision": &in.decision.Action, "note": &in.decision.Note})
		if err == nil {
			err = platform.ValidateNote(in.decision.Note)
		}
	case deactivateClub, reactivateClub:
		err = decodeObject(w, r, map[string]any{"reason": &in.reason})
		if err == nil {
			err = platform.ValidateReason(in.reason)
		}
	case createCampus, createPromotion:
		err = decodeObject(w, r, map[string]any{"name": &in.name})
		if err == nil {
			err = platform.ValidateName(in.name)
		}
	case transferAdmin:
		err = decodeObject(w, r, map[string]any{"successor_id": &in.successor})
		if err == nil && !pathID.MatchString(in.successor) {
			err = platform.ErrInvalid
		}
	default:
		if r.ContentLength != 0 || len(r.TransferEncoding) > 0 {
			err = platform.ErrInvalid
		}
	}
	return in, err
}

func dispatchPlatform(ctx context.Context, tx pgx.Tx, r *http.Request, s identity.Session, in platformInput) (any, int, error) {
	id := r.PathValue("id")
	var result any
	var err error
	status := http.StatusOK
	switch r.Pattern {
	case requestIntegration:
		result, err = platform.Submit(ctx, tx, s.UserID, in.requestID, in.integration)
		status = http.StatusCreated
	case myIntegrations:
		result, err = items(platform.Mine(ctx, tx, s.UserID))
	case withdrawIntegration:
		err = platform.Withdraw(ctx, tx, s.UserID, id, in.requestID)
		status = http.StatusNoContent
	case integrationQueue:
		result, err = items(platform.Queue(ctx, tx, s.UserID, in.status))
	case decideIntegration:
		result, err = platform.Decide(ctx, tx, s.UserID, id, in.requestID, in.decision)
	case deactivateClub:
		err = platform.Deactivate(ctx, tx, s.UserID, id, in.requestID, in.reason)
		status = http.StatusNoContent
	case reactivateClub:
		err = platform.Reactivate(ctx, tx, s.UserID, id, in.requestID, in.reason)
		status = http.StatusNoContent
	case createCampus:
		result, err = platform.CreateCampus(ctx, tx, s.UserID, in.requestID, in.name)
		status = http.StatusCreated
	case createPromotion:
		result, err = platform.CreatePromotion(ctx, tx, s.UserID, id, in.requestID, in.name)
		status = http.StatusCreated
	default:
		err = platform.Transfer(ctx, tx, s, in.successor, in.requestID)
		status = http.StatusNoContent
	}
	if err != nil {
		return nil, 0, err
	}
	return result, status, nil
}
