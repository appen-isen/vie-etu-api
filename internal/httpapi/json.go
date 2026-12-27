package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"unicode/utf8"

	"appen/vie-etu-api/internal/clubs"
	"appen/vie-etu-api/internal/hours"
	"appen/vie-etu-api/internal/identity"
	"appen/vie-etu-api/internal/memberships"
	"appen/vie-etu-api/internal/missions"
	"appen/vie-etu-api/internal/platform"
	"appen/vie-etu-api/internal/profiles"
	"appen/vie-etu-api/internal/social"
)

var errRequestBody = errors.New("corps JSON invalide")

// decodeObject impose les clés exactes du contrat. Le décodeur de structures
// accepte par défaut les différences de casse et les propriétés répétées.
func decodeObject(w http.ResponseWriter, r *http.Request, fields map[string]any) error {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" || len(r.Header.Values("Content-Type")) != 1 {
		return errRequestBody
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8192))
	if err != nil || !utf8.Valid(body) || !json.Valid(body) {
		return errRequestBody
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	if start, err := dec.Token(); err != nil || start != json.Delim('{') || !dec.More() {
		return errRequestBody
	}
	for dec.More() {
		key, err := dec.Token()
		name, ok := key.(string)
		if err != nil || !ok || fields[name] == nil {
			return errRequestBody
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil || string(raw) == "null" || json.Unmarshal(raw, fields[name]) != nil {
			return errRequestBody
		}
		delete(fields, name)
	}
	return nil
}

func writeAPIError(w http.ResponseWriter, err error) {
	status, code := http.StatusServiceUnavailable, "unavailable"
	limit, limited := errors.AsType[*identity.Limited](err)
	switch {
	case limited:
		status, code = http.StatusTooManyRequests, "rate_limited"
		w.Header().Set("Retry-After", strconv.Itoa(limit.Seconds))
	case errors.Is(err, identity.ErrInvalidProof):
		status, code = http.StatusUnauthorized, "invalid_proof"
		w.Header().Set("WWW-Authenticate", "Bearer")
	case errors.Is(err, profiles.ErrLimited), errors.Is(err, social.ErrLimited):
		status, code = http.StatusTooManyRequests, "rate_limited"
		w.Header().Set("Retry-After", "60")
	case errors.Is(err, errRequestBody), errors.Is(err, profiles.ErrInvalid), errors.Is(err, identity.ErrEmailInput):
		status, code = http.StatusBadRequest, "invalid_request"
	case errors.Is(err, profiles.ErrIncomplete):
		status, code = http.StatusBadRequest, "incomplete_profile"
	case errors.Is(err, profiles.ErrAffiliation):
		status, code = http.StatusBadRequest, "invalid_affiliation"
	case errors.Is(err, profiles.ErrTaken):
		status, code = http.StatusConflict, "pseudonym_taken"
	case errors.Is(err, profiles.ErrNotFound):
		status, code = http.StatusNotFound, "not_found"
	case errors.Is(err, profiles.ErrSessionRequired):
		status, code = http.StatusForbidden, "session_required"
	case errors.Is(err, identity.ErrRecentProof):
		status, code = http.StatusForbidden, "reauthentication_required"
	case errors.Is(err, profiles.ErrVerification):
		status, code = http.StatusForbidden, "verification_required"
	case errors.Is(err, profiles.ErrOnboarding):
		status, code = http.StatusForbidden, "onboarding_required"
	case errors.Is(err, memberships.ErrNotStaff), errors.Is(err, clubs.ErrNotStaff):
		status, code = http.StatusForbidden, "club_role_required"
	case errors.Is(err, hours.ErrNotValidator):
		status, code = http.StatusForbidden, "validator_required"
	case errors.Is(err, hours.ErrNotPresident), errors.Is(err, clubs.ErrNotPresident):
		status, code = http.StatusForbidden, "president_required"
	case errors.Is(err, hours.ErrNotAgent):
		status, code = http.StatusForbidden, "school_agent_required"
	case errors.Is(err, social.ErrNotPublisher):
		status, code = http.StatusForbidden, "publisher_required"
	case errors.Is(err, social.ErrNotModerator):
		status, code = http.StatusForbidden, "moderator_required"
	case errors.Is(err, platform.ErrNotAdmin):
		status, code = http.StatusForbidden, "global_admin_required"
	case errors.Is(err, hours.ErrSelfReview), errors.Is(err, platform.ErrSelfDecision), errors.Is(err, social.ErrSelfReview):
		status, code = http.StatusForbidden, "self_review_forbidden"
	case errors.Is(err, clubs.ErrNotFound), errors.Is(err, memberships.ErrNotFound), errors.Is(err, hours.ErrNotFound),
		errors.Is(err, identity.ErrNotFound), errors.Is(err, platform.ErrNotFound), errors.Is(err, clubs.ErrNoMember),
		errors.Is(err, social.ErrNotFound):
		status, code = http.StatusNotFound, "not_found"
	case errors.Is(err, memberships.ErrOpenExists):
		status, code = http.StatusConflict, "request_exists"
	case errors.Is(err, memberships.ErrMember):
		status, code = http.StatusConflict, "already_member"
	case errors.Is(err, memberships.ErrClosed):
		status, code = http.StatusConflict, "request_closed"
	case errors.Is(err, missions.ErrNotMember), errors.Is(err, hours.ErrNotMember):
		status, code = http.StatusConflict, "not_member"
	case errors.Is(err, hours.ErrExists):
		status, code = http.StatusConflict, "declaration_exists"
	case errors.Is(err, hours.ErrClosed):
		status, code = http.StatusConflict, "declaration_closed"
	case errors.Is(err, hours.ErrBalance):
		status, code = http.StatusConflict, "negative_balance"
	case errors.Is(err, platform.ErrNameTaken):
		status, code = http.StatusConflict, "club_name_taken"
	case errors.Is(err, platform.ErrClosed):
		status, code = http.StatusConflict, "integration_closed"
	case errors.Is(err, platform.ErrDeactivated):
		status, code = http.StatusConflict, "club_deactivated"
	case errors.Is(err, platform.ErrBDEExists):
		status, code = http.StatusConflict, "bde_exists"
	case errors.Is(err, social.ErrHidden):
		status, code = http.StatusConflict, "content_hidden"
	case errors.Is(err, social.ErrClosed):
		status, code = http.StatusConflict, "report_closed"
	case errors.Is(err, social.ErrReported):
		status, code = http.StatusConflict, "report_exists"
	case errors.Is(err, platform.ErrExists), errors.Is(err, social.ErrRoleExists):
		status, code = http.StatusConflict, "already_exists"
	case errors.Is(err, platform.ErrActive):
		status, code = http.StatusConflict, "club_active"
	case errors.Is(err, clubs.ErrTransferFirst):
		status, code = http.StatusConflict, "presidency_transfer_required"
	case errors.Is(err, memberships.ErrInvalid), errors.Is(err, clubs.ErrInvalid),
		errors.Is(err, missions.ErrInvalid), errors.Is(err, hours.ErrInvalid), errors.Is(err, platform.ErrInvalid),
		errors.Is(err, social.ErrInvalid):
		status, code = http.StatusBadRequest, "invalid_request"
	}
	writeStatus(w, status, map[string]string{"code": code, "request_id": w.Header().Get("X-Request-ID")})
}
