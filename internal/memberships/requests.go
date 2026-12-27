// Package memberships gère les candidatures d'adhésion aux clubs et leurs décisions.
package memberships

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"appen/vie-etu-api/internal/clubs"
	"appen/vie-etu-api/internal/profiles"
)

// Refus métier indépendants du transport HTTP.
var (
	ErrInvalid    = errors.New("demande d'adhésion invalide")
	ErrNotFound   = errors.New("demande introuvable")
	ErrOpenExists = errors.New("demande déjà en cours")
	ErrMember     = errors.New("adhésion déjà active")
	ErrClosed     = errors.New("demande clôturée")
	ErrNotStaff   = errors.New("équipe du club requise")
)

var uuid = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// Request est la vue du titulaire sur sa propre demande.
type Request struct {
	ID        string  `json:"id"`
	ClubID    string  `json:"club_id"`
	ClubName  string  `json:"club_name"`
	Status    string  `json:"status"`
	Message   string  `json:"message"`
	Note      string  `json:"note"`
	CreatedAt string  `json:"created_at"`
	DecidedAt *string `json:"decided_at"`
}

// Applicant est la projection du candidat visible par l'équipe du club :
// mêmes règles de visibilité que l'annuaire des étudiants.
type Applicant struct {
	ID          string  `json:"id"`
	Pseudonym   string  `json:"pseudonym"`
	Avatar      string  `json:"avatar"`
	Bio         string  `json:"bio"`
	CampusID    string  `json:"campus_id"`
	FirstName   *string `json:"first_name,omitempty"`
	LastName    *string `json:"last_name,omitempty"`
	PromotionID *string `json:"promotion_id,omitempty"`
}

// Queued est la vue de l'équipe sur une demande du club.
type Queued struct {
	Request
	Applicant Applicant `json:"applicant"`
}

func fmtStamp(column string) string {
	return "to_char(" + column + ` AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"')`
}

// ValidateText borne les textes libres sans caractère nul. Le transport
// l'applique avant d'ouvrir une transaction.
func ValidateText(s string) error {
	if utf8.RuneCountInString(s) > 500 || strings.ContainsRune(s, 0) {
		return ErrInvalid
	}
	return nil
}

var requestSelect = `
	SELECT r.id::text, r.club_id::text, c.name, r.status, r.message, r.note,
		` + fmtStamp("r.created_at") + `, ` + fmtStamp("r.decided_at") + `
	FROM studysen.membership_requests r
	JOIN studysen.clubs c ON c.id = r.club_id
`

func requestDest(r *Request) []any {
	return []any{&r.ID, &r.ClubID, &r.ClubName, &r.Status, &r.Message, &r.Note, &r.CreatedAt, &r.DecidedAt}
}

// Submit crée la demande du titulaire. Le profil complété et l'attestation
// vérifiée sont exigés, comme pour consulter l'annuaire.
func Submit(ctx context.Context, tx pgx.Tx, userID, clubID, message string) (Request, error) {
	var r Request
	if !uuid.MatchString(clubID) || ValidateText(message) != nil {
		return r, ErrInvalid
	}
	me, err := profiles.Me(ctx, tx, userID)
	if err != nil {
		return r, err
	}
	if me.OnboardingRequired {
		return r, profiles.ErrOnboarding
	}
	if me.Affiliation == nil {
		return r, profiles.ErrVerification
	}
	exists, err := clubs.Active(ctx, tx, clubID)
	if err != nil {
		return r, err
	}
	if !exists {
		return r, clubs.ErrNotFound
	}
	role, err := clubs.Role(ctx, tx, clubID, userID)
	if err != nil {
		return r, err
	}
	if role != "" {
		return r, ErrMember
	}
	if err := tx.QueryRow(ctx, `
		INSERT INTO studysen.membership_requests (club_id, user_id, message)
		VALUES ($1, $2, $3) RETURNING id::text`, clubID, userID, message).Scan(&r.ID); err != nil {
		if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "23505" && pgErr.ConstraintName == "membership_open" {
			return r, ErrOpenExists
		}
		return r, err
	}
	return loadOwn(ctx, tx, userID, r.ID)
}

// OpenByClub indexe les candidatures ouvertes du titulaire par club.
func OpenByClub(ctx context.Context, tx pgx.Tx, userID string) (map[string]string, error) {
	rows, err := tx.Query(ctx, `
		SELECT club_id::text, status FROM studysen.membership_requests
		WHERE user_id = $1 AND status IN ('pending', 'info_requested')`, userID)
	if err != nil {
		return nil, err
	}
	pairs, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct {
		ClubID string `db:"club_id"`
		Status string `db:"status"`
	}])
	if err != nil {
		return nil, err
	}
	open := make(map[string]string, len(pairs))
	for _, p := range pairs {
		open[p.ClubID] = p.Status
	}
	return open, nil
}

// Latest retourne la demande la plus récente du titulaire pour un club.
func Latest(ctx context.Context, tx pgx.Tx, userID, clubID string) (*Request, error) {
	if !uuid.MatchString(clubID) {
		return nil, ErrInvalid
	}
	var r Request
	err := tx.QueryRow(ctx, requestSelect+`
		WHERE r.user_id = $1 AND r.club_id = $2
		ORDER BY r.created_at DESC, r.id DESC LIMIT 1`, userID, clubID).Scan(requestDest(&r)...)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// Mine liste toutes les candidatures du titulaire, récentes d'abord.
func Mine(ctx context.Context, tx pgx.Tx, userID string) ([]Request, error) {
	rows, err := tx.Query(ctx, requestSelect+`
		WHERE r.user_id = $1 ORDER BY r.created_at DESC, r.id DESC`, userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Request, error) {
		var r Request
		err := row.Scan(requestDest(&r)...)
		return r, err
	})
}

func loadOwn(ctx context.Context, tx pgx.Tx, userID, requestID string) (Request, error) {
	var r Request
	err := tx.QueryRow(ctx, requestSelect+`
		WHERE r.id = $1 AND r.user_id = $2`, requestID, userID).Scan(requestDest(&r)...)
	return r, err
}

// Reply répond à une demande d'informations : elle revient en attente en
// conservant la note de l'équipe comme contexte de lecture.
func Reply(ctx context.Context, tx pgx.Tx, userID, requestID, message string) (Request, error) {
	var r Request
	if !uuid.MatchString(requestID) || ValidateText(message) != nil {
		return r, ErrInvalid
	}
	var status string
	err := tx.QueryRow(ctx, `
		SELECT status FROM studysen.membership_requests
		WHERE id = $1 AND user_id = $2 FOR UPDATE`, requestID, userID).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, ErrNotFound
	}
	if err != nil {
		return r, err
	}
	if status != "info_requested" {
		return r, ErrClosed
	}
	if _, err := tx.Exec(ctx, `
		UPDATE studysen.membership_requests
		SET message = $2, status = 'pending', decided_by = NULL, decided_at = NULL
		WHERE id = $1`, requestID, message); err != nil {
		return r, err
	}
	return loadOwn(ctx, tx, userID, requestID)
}

// Withdraw retire une demande ouverte. L'historique est conservé.
func Withdraw(ctx context.Context, tx pgx.Tx, userID, requestID string) error {
	if !uuid.MatchString(requestID) {
		return ErrInvalid
	}
	tag, err := tx.Exec(ctx, `
		UPDATE studysen.membership_requests SET status = 'withdrawn'
		WHERE id = $1 AND user_id = $2 AND status IN ('pending', 'info_requested')`,
		requestID, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		var exists bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (SELECT FROM studysen.membership_requests WHERE id = $1 AND user_id = $2)`,
			requestID, userID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return ErrNotFound
		}
		return ErrClosed
	}
	return nil
}

// Decision est la décision de l'équipe sur une demande ouverte.
type Decision struct {
	Action string
	Note   string
}

// Validate impose un motif pour le refus et la demande de précisions.
func (d Decision) Validate() error {
	switch d.Action {
	case "accept", "refuse", "info":
	default:
		return ErrInvalid
	}
	if ValidateText(d.Note) != nil {
		return ErrInvalid
	}
	if d.Action != "accept" && strings.TrimSpace(d.Note) == "" {
		return ErrInvalid
	}
	return nil
}

var queuedSelect = `
	SELECT r.id::text, r.club_id::text, c.name, r.status, r.message, r.note,
		` + fmtStamp("r.created_at") + `, ` + fmtStamp("r.decided_at") + `,
		u.id::text, u.pseudonym, p.avatar, p.bio, a.campus_id::text,
		CASE WHEN p.show_name THEN p.first_name END,
		CASE WHEN p.show_name THEN p.last_name END,
		CASE WHEN p.show_promotion THEN a.promotion_id::text END
	FROM studysen.membership_requests r
	JOIN studysen.clubs c ON c.id = r.club_id
	JOIN studysen.users u ON u.id = r.user_id AND u.suspended_at IS NULL
	JOIN studysen.profiles p ON p.user_id = u.id
	JOIN studysen.active_affiliations a ON a.user_id = u.id
`

func queuedDest(q *Queued) []any {
	return append(requestDest(&q.Request),
		&q.Applicant.ID, &q.Applicant.Pseudonym, &q.Applicant.Avatar, &q.Applicant.Bio,
		&q.Applicant.CampusID, &q.Applicant.FirstName, &q.Applicant.LastName,
		&q.Applicant.PromotionID)
}

// Queue liste les candidatures du club pour son équipe, récentes d'abord.
func Queue(ctx context.Context, tx pgx.Tx, clubID, userID string) ([]Queued, error) {
	if !uuid.MatchString(clubID) {
		return nil, clubs.ErrInvalid
	}
	staff, err := clubs.Can(ctx, tx, clubID, userID, clubs.ReviewMemberships)
	if err != nil {
		return nil, err
	}
	if !staff {
		return nil, ErrNotStaff
	}
	rows, err := tx.Query(ctx, queuedSelect+`
		WHERE r.club_id = $1 ORDER BY r.created_at DESC, r.id DESC`, clubID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Queued, error) {
		var q Queued
		err := row.Scan(queuedDest(&q)...)
		return q, err
	})
}

// Decide applique la décision de l'équipe dans la transaction de l'appelant.
// L'acceptation crée l'adhésion dans la même transaction que le changement
// d'état : les deux réussissent ou échouent ensemble.
func Decide(ctx context.Context, tx pgx.Tx, staffID, requestID string, d Decision) (Queued, error) {
	var q Queued
	if err := d.Validate(); err != nil {
		return q, err
	}
	if !uuid.MatchString(requestID) {
		return q, ErrInvalid
	}
	var clubID, applicantID, status string
	err := tx.QueryRow(ctx, `
		SELECT club_id::text, user_id::text, status FROM studysen.membership_requests
		WHERE id = $1 FOR UPDATE`, requestID).Scan(&clubID, &applicantID, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return q, ErrNotFound
	}
	if err != nil {
		return q, err
	}
	staff, err := clubs.Can(ctx, tx, clubID, staffID, clubs.ReviewMemberships)
	if err != nil {
		return q, err
	}
	if !staff {
		return q, ErrNotStaff
	}
	if status != "pending" && status != "info_requested" {
		return q, ErrClosed
	}
	newStatus := map[string]string{"accept": "accepted", "refuse": "refused", "info": "info_requested"}[d.Action]
	note := d.Note
	if d.Action == "accept" {
		note = ""
	}
	tag, err := tx.Exec(ctx, `
		UPDATE studysen.membership_requests
		SET status = $2, note = $3, decided_by = $4, decided_at = clock_timestamp()
		WHERE id = $1 AND status IN ('pending', 'info_requested')`,
		requestID, newStatus, note, staffID)
	if err != nil {
		return q, err
	}
	if tag.RowsAffected() == 0 {
		return q, ErrClosed
	}
	if d.Action == "accept" {
		if err := clubs.Join(ctx, tx, clubID, applicantID); err != nil {
			return q, err
		}
	}
	err = tx.QueryRow(ctx, queuedSelect+` WHERE r.id = $1`, requestID).Scan(queuedDest(&q)...)
	return q, err
}
