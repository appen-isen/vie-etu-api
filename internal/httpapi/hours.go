package httpapi

import (
	"context"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"appen/vie-etu-api/internal/hours"
	"appen/vie-etu-api/internal/identity"
	"appen/vie-etu-api/internal/missions"
	"appen/vie-etu-api/internal/platform"
	"appen/vie-etu-api/internal/social"
)

const (
	assignMission      = "POST /v1/clubs/{id}/missions"
	clubMissions       = "GET /v1/clubs/{id}/missions"
	myMissions         = "GET /v1/me/missions"
	declareHours       = "POST /v1/missions/{id}/declarations"
	resubmitHours      = "PATCH /v1/me/hour-declarations/{id}"
	cancelHours        = "POST /v1/me/hour-declarations/{id}/cancellation"
	myHours            = "GET /v1/me/hours"
	clubDeclarations   = "GET /v1/clubs/{id}/hour-declarations"
	prevalidateHours   = "POST /v1/hour-declarations/{id}/prevalidation"
	schoolDeclarations = "GET /v1/school/hour-declarations"
	approveHours       = "POST /v1/hour-declarations/{id}/approval"
	adjustHours        = "POST /v1/hour-declarations/{id}/adjustments"
	listValidators     = "GET /v1/clubs/{id}/hour-validators"
	grantValidator     = "PUT /v1/clubs/{id}/hour-validators/{user}"
	revokeValidator    = "DELETE /v1/clubs/{id}/hour-validators/{user}"
	myRoles            = "GET /v1/me/roles"
)

func registerHours(mux *http.ServeMux, db Database) {
	registerSession(mux, db, []string{assignMission, clubMissions, myMissions, declareHours,
		resubmitHours, cancelHours, myHours, clubDeclarations, prevalidateHours, schoolDeclarations,
		approveHours, adjustHours, listValidators, grantValidator, revokeValidator, myRoles}, readHoursInput, dispatchHours)
}

// hoursInput porte le corps et la file validés avant la transaction.
type hoursInput struct {
	requestID string
	status    string
	mission   missions.Input
	minutes   int
	comment   string
	decision  hours.Decision
	reason    string
}

func readHoursInput(w http.ResponseWriter, r *http.Request) (hoursInput, error) {
	in := hoursInput{requestID: w.Header().Get("X-Request-ID")}
	for _, name := range []string{"id", "user"} {
		if strings.Contains(r.Pattern, "{"+name+"}") && !pathID.MatchString(r.PathValue(name)) {
			return in, hours.ErrInvalid
		}
	}
	switch r.Pattern {
	case clubDeclarations, schoolDeclarations:
		status, err := queueStatus(r)
		in.status = status
		if err == nil && (r.ContentLength != 0 || len(r.TransferEncoding) > 0) {
			err = hours.ErrInvalid
		}
		return in, err
	}
	if len(r.URL.Query()) != 0 {
		return in, hours.ErrInvalid
	}
	var err error
	switch r.Pattern {
	case assignMission:
		m := &in.mission
		err = decodeObject(w, r, map[string]any{"assignee_id": &m.AssigneeID, "title": &m.Title,
			"description": &m.Description, "reference_minutes": &m.ReferenceMinutes})
		if err == nil {
			err = m.Validate()
		}
	case declareHours, resubmitHours:
		err = decodeObject(w, r, map[string]any{"minutes": &in.minutes, "comment": &in.comment})
		if err == nil {
			err = hours.ValidateMinutes(in.minutes)
		}
		if err == nil {
			err = hours.ValidateText(in.comment)
		}
	case prevalidateHours, approveHours:
		err = decodeObject(w, r, map[string]any{"decision": &in.decision.Action, "note": &in.decision.Note})
		if err == nil {
			err = hours.ValidateText(in.decision.Note)
		}
	case adjustHours:
		err = decodeObject(w, r, map[string]any{"minutes": &in.minutes, "reason": &in.reason})
		if err == nil {
			err = hours.Adjustment{Minutes: in.minutes, Reason: in.reason}.Validate()
		}
	default:
		if r.ContentLength != 0 || len(r.TransferEncoding) > 0 {
			err = hours.ErrInvalid
		}
	}
	return in, err
}

// queueStatus accepte au plus un filtre status ; la file par défaut est
// celle à traiter par le lecteur.
func queueStatus(r *http.Request) (string, error) {
	query := r.URL.Query()
	values, ok := query["status"]
	if len(query) > 1 || (len(query) == 1 && !ok) || len(values) > 1 {
		return "", hours.ErrInvalid
	}
	if ok {
		return values[0], nil
	}
	if r.Pattern == schoolDeclarations {
		return "prevalidated", nil
	}
	return "submitted", nil
}

func dispatchHours(ctx context.Context, tx pgx.Tx, r *http.Request, s identity.Session, in hoursInput) (any, int, error) {
	id := r.PathValue("id")
	var result any
	var err error
	status := http.StatusOK
	switch r.Pattern {
	case assignMission:
		result, err = missions.Assign(ctx, tx, s.UserID, id, in.requestID, in.mission)
		status = http.StatusCreated
	case clubMissions:
		result, err = items(missions.ForClub(ctx, tx, s.UserID, id))
	case myMissions:
		result, err = items(missions.Mine(ctx, tx, s.UserID))
	case declareHours:
		result, err = hours.Submit(ctx, tx, s.UserID, id, in.requestID, in.minutes, in.comment)
		status = http.StatusCreated
	case resubmitHours:
		result, err = hours.Resubmit(ctx, tx, s.UserID, id, in.requestID, in.minutes, in.comment)
	case cancelHours:
		err = hours.Cancel(ctx, tx, s.UserID, id, in.requestID)
		status = http.StatusNoContent
	case myHours:
		result, err = hours.Summary(ctx, tx, s.UserID)
	case myRoles:
		result, err = roles(ctx, tx, s.UserID)
	case clubDeclarations:
		result, err = items(hours.Queue(ctx, tx, s.UserID, id, in.status))
	case prevalidateHours:
		result, err = hours.Prevalidate(ctx, tx, s.UserID, id, in.requestID, in.decision)
	case schoolDeclarations:
		result, err = items(hours.SchoolQueue(ctx, tx, s.UserID, in.status))
	case approveHours:
		result, err = hours.Approve(ctx, tx, s.UserID, id, in.requestID, in.decision)
	case adjustHours:
		result, err = hours.Adjust(ctx, tx, s.UserID, id, in.requestID,
			hours.Adjustment{Minutes: in.minutes, Reason: in.reason})
	case listValidators:
		result, err = items(hours.Validators(ctx, tx, s.UserID, id))
	case grantValidator:
		result, err = hours.Grant(ctx, tx, s.UserID, id, r.PathValue("user"), in.requestID)
	case revokeValidator:
		err = hours.Revoke(ctx, tx, s.UserID, id, r.PathValue("user"), in.requestID)
		status = http.StatusNoContent
	default:
		err = hours.ErrNotFound
	}
	if err != nil {
		return nil, 0, err
	}
	return result, status, nil
}

// items place une liste dans l'objet {"items": [...]} du contrat.
func items[T any](list []T, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	return map[string]any{"items": list}, nil
}

// rolesView ajoute le mandat global aux rôles de club et scolaires.
type rolesView struct {
	hours.Permissions
	ScopedRoles []social.ScopedRole `json:"scoped_roles"`
	GlobalAdmin bool                `json:"global_admin"`
}

func roles(ctx context.Context, tx pgx.Tx, userID string) (rolesView, error) {
	p, err := hours.Roles(ctx, tx, userID)
	if err != nil {
		return rolesView{}, err
	}
	scoped, err := social.MyRoles(ctx, tx, userID)
	if err != nil {
		return rolesView{}, err
	}
	admin, err := platform.IsAdmin(ctx, tx, userID)
	return rolesView{Permissions: p, ScopedRoles: scoped, GlobalAdmin: admin}, err
}
