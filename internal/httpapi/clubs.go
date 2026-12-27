package httpapi

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"appen/vie-etu-api/internal/clubs"
	"appen/vie-etu-api/internal/identity"
	"appen/vie-etu-api/internal/memberships"
)

const (
	listClubs       = "GET /v1/clubs"
	getClub         = "GET /v1/clubs/{id}"
	clubQueue       = "GET /v1/clubs/{id}/requests"
	createRequest   = "POST /v1/clubs/{id}/requests"
	myRequests      = "GET /v1/me/club-requests"
	replyRequest    = "PATCH /v1/me/club-requests/{id}"
	withdrawRequest = "POST /v1/me/club-requests/{id}/withdrawal"
	decideRequest   = "POST /v1/club-requests/{id}/decision"
	editClub        = "PATCH /v1/clubs/{id}"
	clubMembers     = "GET /v1/clubs/{id}/members"
	setMemberRole   = "PUT /v1/clubs/{id}/members/{user}"
	removeMember    = "DELETE /v1/clubs/{id}/members/{user}"
	leaveClub       = "DELETE /v1/me/clubs/{id}"
	transferClub    = "POST /v1/clubs/{id}/presidency"
)

func registerClubs(mux *http.ServeMux, db Database) {
	registerSession(mux, db, []string{listClubs, getClub, clubQueue, createRequest,
		myRequests, replyRequest, withdrawRequest, decideRequest, editClub, clubMembers, setMemberRole,
		removeMember, leaveClub, transferClub}, readClubInput, dispatchClub)
}

// clubView fusionne la fiche du club avec l'état du lecteur.
type clubView struct {
	clubs.Club
	MyRequestStatus *string `json:"my_request_status"`
	MyRole          *string `json:"my_role"`
}

// clubDetailView ajoute l'équipe officielle et la dernière demande du lecteur.
type clubDetailView struct {
	clubs.Detail
	MyRequestStatus *string              `json:"my_request_status"`
	MyRole          *string              `json:"my_role"`
	MyRequest       *memberships.Request `json:"my_request"`
}

// clubInput porte le corps validé avant l'ouverture de la transaction.
type clubInput struct {
	message, action, note string
	update                clubs.Update
	assignment            clubs.Assignment
	successor             string
	requestID             string
}

var pathID = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func readClubInput(w http.ResponseWriter, r *http.Request) (clubInput, error) {
	in := clubInput{requestID: w.Header().Get("X-Request-ID")}
	for _, name := range []string{"id", "user"} {
		if strings.Contains(r.Pattern, "{"+name+"}") && !pathID.MatchString(r.PathValue(name)) {
			return in, memberships.ErrInvalid
		}
	}
	switch r.Pattern {
	case createRequest:
		err := decodeObject(w, r, map[string]any{"message": &in.message})
		if err == nil {
			err = memberships.ValidateText(in.message)
		}
		return in, err
	case replyRequest:
		err := decodeObject(w, r, map[string]any{"message": &in.message})
		if err == nil && in.message == "" {
			err = memberships.ErrInvalid
		}
		if err == nil {
			err = memberships.ValidateText(in.message)
		}
		return in, err
	case decideRequest:
		err := decodeObject(w, r, map[string]any{"decision": &in.action, "note": &in.note})
		if err == nil {
			err = memberships.ValidateText(in.note)
		}
		return in, err
	case editClub:
		u := &in.update
		err := decodeObject(w, r, map[string]any{"logo": &u.Logo, "description": &u.Description, "activity": &u.Activity})
		if err == nil {
			err = u.Validate()
		}
		return in, err
	case setMemberRole:
		a := &in.assignment
		err := decodeObject(w, r, map[string]any{"role": &a.Role, "mandate_ends_at": &a.EndsAt})
		if err == nil {
			err = a.Validate(time.Now())
		}
		return in, err
	case transferClub:
		err := decodeObject(w, r, map[string]any{"successor_id": &in.successor})
		if err == nil && !pathID.MatchString(in.successor) {
			err = clubs.ErrInvalid
		}
		return in, err
	default:
		if r.ContentLength != 0 || len(r.TransferEncoding) > 0 {
			return in, memberships.ErrInvalid
		}
		return in, nil
	}
}

func dispatchClub(ctx context.Context, tx pgx.Tx, r *http.Request, s identity.Session, in clubInput) (any, int, error) {
	switch r.Pattern {
	case listClubs:
		list, err := clubs.List(ctx, tx)
		if err != nil {
			return nil, 0, err
		}
		open, err := memberships.OpenByClub(ctx, tx, s.UserID)
		if err != nil {
			return nil, 0, err
		}
		roles, err := clubs.Roles(ctx, tx, s.UserID)
		if err != nil {
			return nil, 0, err
		}
		items := make([]clubView, len(list))
		for i, c := range list {
			items[i].Club = c
			if status, ok := open[c.ID]; ok {
				items[i].MyRequestStatus = &status
			}
			if role, ok := roles[c.ID]; ok {
				items[i].MyRole = &role
			}
		}
		return map[string]any{"items": items}, http.StatusOK, nil
	case getClub:
		view, err := detailView(ctx, tx, s.UserID, r.PathValue("id"))
		return view, http.StatusOK, err
	case clubQueue:
		queue, err := memberships.Queue(ctx, tx, r.PathValue("id"), s.UserID)
		if err != nil {
			return nil, 0, err
		}
		return map[string]any{"items": queue}, http.StatusOK, nil
	case createRequest:
		created, err := memberships.Submit(ctx, tx, s.UserID, r.PathValue("id"), in.message)
		if err != nil {
			return nil, 0, err
		}
		return created, http.StatusCreated, nil
	case myRequests:
		list, err := memberships.Mine(ctx, tx, s.UserID)
		if err != nil {
			return nil, 0, err
		}
		return map[string]any{"items": list}, http.StatusOK, nil
	case replyRequest:
		replied, err := memberships.Reply(ctx, tx, s.UserID, r.PathValue("id"), in.message)
		if err != nil {
			return nil, 0, err
		}
		return replied, http.StatusOK, nil
	case withdrawRequest:
		if err := memberships.Withdraw(ctx, tx, s.UserID, r.PathValue("id")); err != nil {
			return nil, 0, err
		}
		return nil, http.StatusNoContent, nil
	case editClub:
		if err := clubs.Edit(ctx, tx, s.UserID, r.PathValue("id"), in.requestID, in.update); err != nil {
			return nil, 0, err
		}
		view, err := detailView(ctx, tx, s.UserID, r.PathValue("id"))
		return view, http.StatusOK, err
	case clubMembers:
		list, err := items(clubs.Members(ctx, tx, s.UserID, r.PathValue("id")))
		return list, http.StatusOK, err
	case setMemberRole:
		m, err := clubs.SetRole(ctx, tx, s.UserID, r.PathValue("id"), r.PathValue("user"), in.requestID, in.assignment)
		return m, http.StatusOK, err
	case removeMember:
		return nil, http.StatusNoContent, clubs.Remove(ctx, tx, s.UserID, r.PathValue("id"), r.PathValue("user"), in.requestID)
	case leaveClub:
		return nil, http.StatusNoContent, clubs.Leave(ctx, tx, s.UserID, r.PathValue("id"), in.requestID)
	case transferClub:
		return nil, http.StatusNoContent, clubs.TransferPresidency(ctx, tx, s, r.PathValue("id"), in.successor, in.requestID)
	case decideRequest:
		decided, err := memberships.Decide(ctx, tx, s.UserID, r.PathValue("id"),
			memberships.Decision{Action: in.action, Note: in.note})
		if err != nil {
			return nil, 0, err
		}
		return decided, http.StatusOK, nil
	default:
		return nil, 0, memberships.ErrNotFound
	}
}

// detailView fusionne la fiche, l'équipe et l'état du lecteur.
func detailView(ctx context.Context, tx pgx.Tx, userID, clubID string) (clubDetailView, error) {
	d, err := clubs.Get(ctx, tx, clubID)
	if err != nil {
		return clubDetailView{}, err
	}
	latest, err := memberships.Latest(ctx, tx, userID, d.ID)
	if err != nil {
		return clubDetailView{}, err
	}
	role, err := clubs.Role(ctx, tx, d.ID, userID)
	if err != nil {
		return clubDetailView{}, err
	}
	view := clubDetailView{Detail: d, MyRequest: latest}
	if latest != nil {
		view.MyRequestStatus = &latest.Status
	}
	if role != "" {
		view.MyRole = &role
	}
	return view, nil
}
