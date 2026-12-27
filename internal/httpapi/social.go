package httpapi

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"appen/vie-etu-api/internal/identity"
	"appen/vie-etu-api/internal/social"
)

const (
	feed           = "GET /v1/feed"
	createPost     = "POST /v1/posts"
	getPost        = "GET /v1/posts/{id}"
	editPost       = "PATCH /v1/posts/{id}"
	deletePost     = "DELETE /v1/posts/{id}"
	listComments   = "GET /v1/posts/{id}/comments"
	addComment     = "POST /v1/posts/{id}/comments"
	deleteComment  = "DELETE /v1/comments/{id}"
	react          = "PUT /v1/posts/{id}/reaction"
	unreact        = "DELETE /v1/posts/{id}/reaction"
	report         = "POST /v1/reports"
	reportQueue    = "GET /v1/moderation/reports"
	decideReport   = "POST /v1/moderation/reports/{id}/decision"
	listRoles      = "GET /v1/admin/roles"
	assignRole     = "POST /v1/admin/roles"
	revokeRole     = "DELETE /v1/admin/roles/{id}"
	defaultFeedLen = 20
)

func registerSocial(mux *http.ServeMux, db Database) {
	registerSession(mux, db, []string{feed, createPost, getPost, editPost, deletePost, listComments, addComment,
		deleteComment, react, unreact, report, reportQueue, decideReport, listRoles, assignRole, revokeRole},
		readSocialInput, dispatchSocial)
}

// socialInput porte le corps et la requête validés avant la transaction.
type socialInput struct {
	requestID string
	text      string
	draft     social.Draft
	feed      social.FeedQuery
	report    social.ReportInput
	decision  social.Decision
	grant     social.Grant
	status    string
}

func readSocialInput(w http.ResponseWriter, r *http.Request) (socialInput, error) {
	in := socialInput{requestID: w.Header().Get("X-Request-ID"), status: "open"}
	if strings.Contains(r.Pattern, "{id}") && !pathID.MatchString(r.PathValue("id")) {
		return in, social.ErrInvalid
	}
	query := r.URL.Query()
	allowed := map[string][]string{feed: {"before", "limit", "club_id"}, reportQueue: {"status"}}[r.Pattern]
	for key, values := range query {
		if len(values) != 1 || !contains(allowed, key) {
			return in, social.ErrInvalid
		}
	}
	var err error
	switch r.Pattern {
	case feed:
		in.feed = social.FeedQuery{Before: query.Get("before"), ClubID: query.Get("club_id"), Limit: defaultFeedLen}
		if raw := query.Get("limit"); raw != "" {
			in.feed.Limit, err = strconv.Atoi(raw)
			if err != nil {
				return in, social.ErrInvalid
			}
		}
	case reportQueue:
		if query.Has("status") {
			in.status = query.Get("status")
		}
	case createPost:
		d := &in.draft
		d.Author, d.Audience = "self", "campus"
		err = decodeObject(w, r, map[string]any{"body": &d.Body, "author": &d.Author, "club_id": &d.ClubID,
			"promotion_id": &d.PromotionID, "audience": &d.Audience, "campus_ids": &d.CampusIDs})
		if err == nil {
			err = d.Validate()
		}
	case editPost:
		err = decodeObject(w, r, map[string]any{"body": &in.text})
		if err == nil {
			err = social.ValidateText(in.text, 2000)
		}
	case addComment:
		err = decodeObject(w, r, map[string]any{"body": &in.text})
		if err == nil {
			err = social.ValidateText(in.text, 1000)
		}
	case react:
		err = decodeObject(w, r, map[string]any{"emoji": &in.text})
		if err == nil {
			err = social.ValidateEmoji(in.text)
		}
	case report:
		p := &in.report
		err = decodeObject(w, r, map[string]any{"post_id": &p.PostID, "comment_id": &p.CommentID, "reason": &p.Reason})
		if err == nil {
			err = p.Validate()
		}
	case decideReport:
		err = decodeObject(w, r, map[string]any{"decision": &in.decision.Action, "note": &in.decision.Note})
		if err == nil {
			err = in.decision.Validate()
		}
	case assignRole:
		g := &in.grant
		err = decodeObject(w, r, map[string]any{"user_id": &g.UserID, "role": &g.Role, "campus_id": &g.CampusID,
			"promotion_id": &g.PromotionID, "ends_at": &g.EndsAt})
		if err == nil {
			err = g.Validate(time.Now())
		}
	default:
		if r.ContentLength != 0 || len(r.TransferEncoding) > 0 {
			err = social.ErrInvalid
		}
	}
	return in, err
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func dispatchSocial(ctx context.Context, tx pgx.Tx, r *http.Request, s identity.Session, in socialInput) (any, int, error) {
	id := r.PathValue("id")
	var result any
	var err error
	status := http.StatusOK
	switch r.Pattern {
	case feed:
		var posts []social.Post
		posts, err = social.Feed(ctx, tx, s.UserID, in.feed)
		var next *string
		if len(posts) == in.feed.Limit {
			next = &posts[len(posts)-1].ID
		}
		result = map[string]any{"items": posts, "next_before": next}
	case createPost:
		result, err = social.Create(ctx, tx, s.UserID, in.draft)
		status = http.StatusCreated
	case getPost:
		result, err = social.Get(ctx, tx, s.UserID, id)
	case editPost:
		result, err = social.Edit(ctx, tx, s.UserID, id, in.text)
	case deletePost:
		err, status = social.Delete(ctx, tx, s.UserID, id, in.requestID), http.StatusNoContent
	case listComments:
		result, err = items(social.Comments(ctx, tx, s.UserID, id))
	case addComment:
		result, err = social.AddComment(ctx, tx, s.UserID, id, in.text)
		status = http.StatusCreated
	case deleteComment:
		err, status = social.DeleteComment(ctx, tx, s.UserID, id), http.StatusNoContent
	case react:
		result, err = social.React(ctx, tx, s.UserID, id, in.text)
	case unreact:
		err, status = social.Unreact(ctx, tx, s.UserID, id), http.StatusNoContent
	case report:
		var reportID string
		reportID, err = social.Report(ctx, tx, s.UserID, in.report)
		result, status = map[string]string{"id": reportID}, http.StatusCreated
	case reportQueue:
		result, err = items(social.Queue(ctx, tx, s.UserID, in.status))
	case decideReport:
		result, err = social.Decide(ctx, tx, s.UserID, id, in.requestID, in.decision)
	case listRoles:
		result, err = items(social.ListRoles(ctx, tx, s.UserID))
	case assignRole:
		result, err = social.AssignRole(ctx, tx, s.UserID, in.requestID, in.grant)
		status = http.StatusCreated
	default:
		err, status = social.RevokeRole(ctx, tx, s.UserID, id, in.requestID), http.StatusNoContent
	}
	if err != nil {
		return nil, 0, err
	}
	return result, status, nil
}
