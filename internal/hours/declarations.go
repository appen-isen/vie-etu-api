// Package hours gère les déclarations d'heures, leurs deux niveaux de revue
// et le registre des crédits.
package hours

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"appen/vie-etu-api/internal/clubs"
)

// Refus métier indépendants du transport HTTP.
var (
	ErrInvalid      = errors.New("déclaration invalide")
	ErrNotFound     = errors.New("déclaration introuvable")
	ErrExists       = errors.New("déclaration déjà en cours pour cette mission")
	ErrClosed       = errors.New("transition refusée dans l'état courant")
	ErrNotMember    = errors.New("adhésion au club requise")
	ErrNotValidator = errors.New("droit de prévalidation requis")
	ErrNotAgent     = errors.New("agent de l'administration scolaire requis")
	ErrNotPresident = errors.New("présidence du club requise")
	ErrSelfReview   = errors.New("revue de sa propre déclaration ou double revue interdite")
	ErrBalance      = errors.New("ajustement rendant le solde négatif")
)

// Bornes documentées dans la page « Module Missions et heures » de la
// documentation des mainteneurs : hypothèses du pilote, pas des règles
// institutionnelles.
const (
	maxMinutes = 1440
	maxText    = 500
	queueLimit = 200
)

var uuid = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// ValidateText borne les textes libres sans caractère nul. Le transport
// l'applique avant d'ouvrir une transaction.
func ValidateText(s string) error {
	if utf8.RuneCountInString(s) > maxText || strings.ContainsRune(s, 0) {
		return ErrInvalid
	}
	return nil
}

// ValidateMinutes refuse les durées nulles, négatives ou hors borne.
func ValidateMinutes(minutes int) error {
	if minutes < 1 || minutes > maxMinutes {
		return ErrInvalid
	}
	return nil
}

// Declaration est la vue du titulaire. credited_minutes est la somme du
// registre : zéro tant que l'administration n'a pas approuvé.
type Declaration struct {
	ID               string  `json:"id"`
	MissionID        string  `json:"mission_id"`
	MissionTitle     string  `json:"mission_title"`
	ClubID           string  `json:"club_id"`
	ClubName         string  `json:"club_name"`
	Minutes          int     `json:"minutes"`
	Comment          string  `json:"comment"`
	Status           string  `json:"status"`
	Note             string  `json:"note"`
	SubmittedAt      string  `json:"submitted_at"`
	ClubReviewedAt   *string `json:"club_reviewed_at"`
	SchoolReviewedAt *string `json:"school_reviewed_at"`
	CreditedMinutes  int     `json:"credited_minutes"`
}

// Student est la projection minimale du déclarant pour les valideurs.
type Student struct {
	ID        string `json:"id"`
	Pseudonym string `json:"pseudonym"`
	Avatar    string `json:"avatar"`
}

// Queued est la vue des valideurs du club et de l'administration.
type Queued struct {
	Declaration
	Student Student `json:"student"`
}

func stamp(column string) string {
	return "to_char(" + column + ` AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"')`
}

var declarationSelect = `
	SELECT d.id::text, d.mission_id::text, m.title, d.club_id::text, c.name, d.minutes, d.comment,
		d.status, d.note, ` + stamp("d.submitted_at") + `, ` + stamp("d.club_reviewed_at") + `,
		` + stamp("d.school_reviewed_at") + `,
		COALESCE((SELECT sum(l.minutes) FROM studysen.hour_ledger l WHERE l.declaration_id = d.id), 0)::int,
		u.id::text, COALESCE(u.pseudonym, ''), COALESCE(p.avatar, '')
	FROM studysen.hour_declarations d
	JOIN studysen.missions m ON m.id = d.mission_id
	JOIN studysen.clubs c ON c.id = d.club_id
	JOIN studysen.users u ON u.id = d.user_id
	LEFT JOIN studysen.profiles p ON p.user_id = u.id
`

func collect(rows pgx.Rows) ([]Queued, error) {
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Queued, error) {
		var q Queued
		d := &q.Declaration
		err := row.Scan(&d.ID, &d.MissionID, &d.MissionTitle, &d.ClubID, &d.ClubName, &d.Minutes,
			&d.Comment, &d.Status, &d.Note, &d.SubmittedAt, &d.ClubReviewedAt, &d.SchoolReviewedAt,
			&d.CreditedMinutes, &q.Student.ID, &q.Student.Pseudonym, &q.Student.Avatar)
		return q, err
	})
}

func load(ctx context.Context, tx pgx.Tx, id string) (Queued, error) {
	rows, err := tx.Query(ctx, declarationSelect+` WHERE d.id = $1`, id)
	if err != nil {
		return Queued{}, err
	}
	list, err := collect(rows)
	if err != nil {
		return Queued{}, err
	}
	if len(list) == 0 {
		return Queued{}, ErrNotFound
	}
	return list[0], nil
}

type event struct {
	actor, club, subject, resource, action, note, requestID string
}

func record(ctx context.Context, tx pgx.Tx, e event) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO studysen.hour_events (actor_id, club_id, subject_id, resource_id, action, note, request_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		e.actor, e.club, e.subject, e.resource, e.action, e.note, e.requestID)
	return err
}

// locked est l'état d'une déclaration verrouillée pour une transition.
type locked struct {
	clubID, campusID, userID, status string
	clubReviewer                     *string
	minutes                          int
}

// lock sérialise les transitions concurrentes d'une même déclaration : la
// seconde requête relit l'état validé par la première.
func lock(ctx context.Context, tx pgx.Tx, id string) (locked, error) {
	var l locked
	if !uuid.MatchString(id) {
		return l, ErrInvalid
	}
	err := tx.QueryRow(ctx, `
		SELECT d.club_id::text, c.campus_id::text, d.user_id::text, d.status, d.club_reviewed_by::text, d.minutes
		FROM studysen.hour_declarations d JOIN studysen.clubs c ON c.id = d.club_id
		WHERE d.id = $1 FOR UPDATE OF d`, id).Scan(&l.clubID, &l.campusID, &l.userID, &l.status, &l.clubReviewer, &l.minutes)
	if errors.Is(err, pgx.ErrNoRows) {
		return l, ErrNotFound
	}
	return l, err
}

func isMember(ctx context.Context, tx pgx.Tx, clubID, userID string) error {
	role, err := clubs.Role(ctx, tx, clubID, userID)
	if err != nil {
		return err
	}
	if role == "" {
		return ErrNotMember
	}
	return nil
}

// Submit déclare les minutes réalisées sur une mission attribuée au
// titulaire, toujours membre du club.
func Submit(ctx context.Context, tx pgx.Tx, userID, missionID, requestID string, minutes int, comment string) (Declaration, error) {
	if !uuid.MatchString(missionID) || ValidateMinutes(minutes) != nil || ValidateText(comment) != nil {
		return Declaration{}, ErrInvalid
	}
	// Les dépôts concurrents sont sérialisés par l'index unique declaration_live.
	var clubID string
	err := tx.QueryRow(ctx, `
		SELECT club_id::text FROM studysen.missions WHERE id = $1 AND assignee_id = $2`,
		missionID, userID).Scan(&clubID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Declaration{}, ErrNotFound
	}
	if err != nil {
		return Declaration{}, err
	}
	if err := isMember(ctx, tx, clubID, userID); err != nil {
		return Declaration{}, err
	}
	var id string
	if err := tx.QueryRow(ctx, `
		INSERT INTO studysen.hour_declarations (mission_id, club_id, user_id, minutes, comment)
		VALUES ($1, $2, $3, $4, $5) RETURNING id::text`,
		missionID, clubID, userID, minutes, comment).Scan(&id); err != nil {
		if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "23505" && pgErr.ConstraintName == "declaration_live" {
			return Declaration{}, ErrExists
		}
		return Declaration{}, err
	}
	if err := record(ctx, tx, event{userID, clubID, userID, id, "declaration.submitted", "", requestID}); err != nil {
		return Declaration{}, err
	}
	q, err := load(ctx, tx, id)
	return q.Declaration, err
}

// own verrouille une déclaration du titulaire. Celle d'un tiers est
// introuvable pour ne pas révéler son existence.
func own(ctx context.Context, tx pgx.Tx, userID, id string) (locked, error) {
	l, err := lock(ctx, tx, id)
	if err == nil && l.userID != userID {
		err = ErrNotFound
	}
	return l, err
}

// Resubmit corrige une déclaration retournée : elle repasse au club et les
// deux revues précédentes sont effacées de la ligne, pas de l'historique.
func Resubmit(ctx context.Context, tx pgx.Tx, userID, id, requestID string, minutes int, comment string) (Declaration, error) {
	if ValidateMinutes(minutes) != nil || ValidateText(comment) != nil {
		return Declaration{}, ErrInvalid
	}
	l, err := own(ctx, tx, userID, id)
	if err != nil {
		return Declaration{}, err
	}
	if l.status != "returned" {
		return Declaration{}, ErrClosed
	}
	if err := isMember(ctx, tx, l.clubID, userID); err != nil {
		return Declaration{}, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE studysen.hour_declarations
		SET minutes = $2, comment = $3, status = 'submitted', submitted_at = clock_timestamp(),
			club_reviewed_by = NULL, club_reviewed_at = NULL, school_reviewed_by = NULL, school_reviewed_at = NULL
		WHERE id = $1`, id, minutes, comment); err != nil {
		return Declaration{}, err
	}
	if err := record(ctx, tx, event{userID, l.clubID, userID, id, "declaration.resubmitted", "", requestID}); err != nil {
		return Declaration{}, err
	}
	q, err := load(ctx, tx, id)
	return q.Declaration, err
}

// Cancel annule une déclaration non approuvée et libère la mission.
func Cancel(ctx context.Context, tx pgx.Tx, userID, id, requestID string) error {
	l, err := own(ctx, tx, userID, id)
	if err != nil {
		return err
	}
	switch l.status {
	case "submitted", "prevalidated", "returned":
	default:
		return ErrClosed
	}
	if _, err := tx.Exec(ctx, `UPDATE studysen.hour_declarations SET status = 'cancelled' WHERE id = $1`, id); err != nil {
		return err
	}
	return record(ctx, tx, event{userID, l.clubID, userID, id, "declaration.cancelled", "", requestID})
}

// Decision est la revue d'une déclaration par le club ou l'administration.
type Decision struct {
	Action string
	Note   string
}

// validate impose un motif pour les retours et refus.
func (d Decision) validate(accept string) error {
	if d.Action != accept && d.Action != "return" && d.Action != "refuse" {
		return ErrInvalid
	}
	if ValidateText(d.Note) != nil || (d.Action != accept && strings.TrimSpace(d.Note) == "") {
		return ErrInvalid
	}
	return nil
}

func (d Decision) status(accepted string) string {
	switch d.Action {
	case "return":
		return "returned"
	case "refuse":
		return "refused"
	default:
		return accepted
	}
}

// Queue liste les déclarations du club dans un état donné, pour ses
// valideurs. Les plus anciennes d'abord : c'est l'ordre de traitement.
func Queue(ctx context.Context, tx pgx.Tx, validatorID, clubID, status string) ([]Queued, error) {
	if !uuid.MatchString(clubID) {
		return nil, clubs.ErrInvalid
	}
	if !validStatus(status) {
		return nil, ErrInvalid
	}
	ok, err := canValidate(ctx, tx, clubID, validatorID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrNotValidator
	}
	rows, err := tx.Query(ctx, declarationSelect+`
		WHERE d.club_id = $1 AND d.status = $2 ORDER BY d.submitted_at, d.id LIMIT $3`,
		clubID, status, queueLimit)
	if err != nil {
		return nil, err
	}
	return collect(rows)
}

func validStatus(status string) bool {
	switch status {
	case "submitted", "prevalidated", "approved", "returned", "refused", "cancelled":
		return true
	}
	return false
}

// Prevalidate applique la revue du club. Une prévalidation ne crédite rien.
func Prevalidate(ctx context.Context, tx pgx.Tx, validatorID, id, requestID string, d Decision) (Queued, error) {
	if err := d.validate("prevalidate"); err != nil {
		return Queued{}, err
	}
	l, err := lock(ctx, tx, id)
	if err != nil {
		return Queued{}, err
	}
	ok, err := canValidate(ctx, tx, l.clubID, validatorID)
	if err != nil {
		return Queued{}, err
	}
	if !ok {
		return Queued{}, ErrNotValidator
	}
	if l.userID == validatorID {
		return Queued{}, ErrSelfReview
	}
	if l.status != "submitted" {
		return Queued{}, ErrClosed
	}
	status := d.status("prevalidated")
	note := d.Note
	if status == "prevalidated" {
		note = ""
	}
	if _, err := tx.Exec(ctx, `
		UPDATE studysen.hour_declarations
		SET status = $2, note = $3, club_reviewed_by = $4, club_reviewed_at = clock_timestamp()
		WHERE id = $1`, id, status, note, validatorID); err != nil {
		return Queued{}, err
	}
	if err := record(ctx, tx, event{validatorID, l.clubID, l.userID, id, "declaration." + status, note, requestID}); err != nil {
		return Queued{}, err
	}
	return load(ctx, tx, id)
}

func isAgent(ctx context.Context, tx pgx.Tx, userID, campusID string) (bool, error) {
	var ok bool
	err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT FROM studysen.school_agents
			WHERE user_id = $1 AND campus_id = $2 AND revoked_at IS NULL)`, userID, campusID).Scan(&ok)
	return ok, err
}

// SchoolQueue liste les déclarations des campus de l'agent dans un état
// donné. Un agent sans campus actif n'a accès à aucune file.
func SchoolQueue(ctx context.Context, tx pgx.Tx, agentID, status string) ([]Queued, error) {
	if status != "prevalidated" && status != "approved" {
		return nil, ErrInvalid
	}
	var active bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT FROM studysen.school_agents WHERE user_id = $1 AND revoked_at IS NULL)`,
		agentID).Scan(&active); err != nil {
		return nil, err
	}
	if !active {
		return nil, ErrNotAgent
	}
	rows, err := tx.Query(ctx, declarationSelect+`
		JOIN studysen.school_agents a ON a.campus_id = c.campus_id AND a.user_id = $1 AND a.revoked_at IS NULL
		WHERE d.status = $2 AND d.user_id <> $1 ORDER BY d.submitted_at, d.id LIMIT $3`,
		agentID, status, queueLimit)
	if err != nil {
		return nil, err
	}
	return collect(rows)
}

// schoolLock verrouille la déclaration et vérifie l'habilitation de l'agent
// sur le campus du club, puis la séparation des revues.
func schoolLock(ctx context.Context, tx pgx.Tx, agentID, id string) (locked, error) {
	l, err := lock(ctx, tx, id)
	if err != nil {
		return l, err
	}
	ok, err := isAgent(ctx, tx, agentID, l.campusID)
	if err != nil {
		return l, err
	}
	if !ok {
		return l, ErrNotAgent
	}
	if l.userID == agentID || (l.clubReviewer != nil && *l.clubReviewer == agentID) {
		return l, ErrSelfReview
	}
	return l, nil
}

// Approve applique la décision de l'administration. L'approbation crédite
// les minutes déclarées une seule fois, dans la transaction du changement
// d'état ; l'index unique du registre refuse tout second crédit.
func Approve(ctx context.Context, tx pgx.Tx, agentID, id, requestID string, d Decision) (Queued, error) {
	if err := d.validate("approve"); err != nil {
		return Queued{}, err
	}
	l, err := schoolLock(ctx, tx, agentID, id)
	if err != nil {
		return Queued{}, err
	}
	if l.status != "prevalidated" {
		return Queued{}, ErrClosed
	}
	status := d.status("approved")
	note := d.Note
	if status == "approved" {
		note = ""
	}
	if _, err := tx.Exec(ctx, `
		UPDATE studysen.hour_declarations
		SET status = $2, note = $3, school_reviewed_by = $4, school_reviewed_at = clock_timestamp()
		WHERE id = $1`, id, status, note, agentID); err != nil {
		return Queued{}, err
	}
	if status == "approved" {
		if _, err := tx.Exec(ctx, `
			INSERT INTO studysen.hour_ledger (declaration_id, user_id, kind, minutes, actor_id)
			VALUES ($1, $2, 'credit', $3, $4)`, id, l.userID, l.minutes, agentID); err != nil {
			return Queued{}, err
		}
	}
	if err := record(ctx, tx, event{agentID, l.clubID, l.userID, id, "declaration." + status, note, requestID}); err != nil {
		return Queued{}, err
	}
	return load(ctx, tx, id)
}

// Adjustment corrige le crédit d'une déclaration approuvée, avec un motif.
type Adjustment struct {
	Minutes int
	Reason  string
}

// Validate refuse les ajustements nuls, hors borne ou sans motif.
func (a Adjustment) Validate() error {
	if a.Minutes == 0 || a.Minutes < -maxMinutes || a.Minutes > maxMinutes ||
		ValidateText(a.Reason) != nil || strings.TrimSpace(a.Reason) == "" {
		return ErrInvalid
	}
	return nil
}

// Adjust ajoute une écriture de correction au registre. La déclaration et
// son crédit initial restent inchangés ; le solde par déclaration reste
// positif ou nul.
func Adjust(ctx context.Context, tx pgx.Tx, agentID, id, requestID string, a Adjustment) (Queued, error) {
	if err := a.Validate(); err != nil {
		return Queued{}, err
	}
	l, err := schoolLock(ctx, tx, agentID, id)
	if err != nil {
		return Queued{}, err
	}
	if l.status != "approved" {
		return Queued{}, ErrClosed
	}
	var balance int
	if err := tx.QueryRow(ctx, `
		SELECT COALESCE(sum(minutes), 0)::int FROM studysen.hour_ledger WHERE declaration_id = $1`, id).Scan(&balance); err != nil {
		return Queued{}, err
	}
	if balance+a.Minutes < 0 {
		return Queued{}, ErrBalance
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO studysen.hour_ledger (declaration_id, user_id, kind, minutes, reason, actor_id)
		VALUES ($1, $2, 'adjustment', $3, $4, $5)`, id, l.userID, a.Minutes, a.Reason, agentID); err != nil {
		return Queued{}, err
	}
	if err := record(ctx, tx, event{agentID, l.clubID, l.userID, id, "declaration.adjusted", a.Reason, requestID}); err != nil {
		return Queued{}, err
	}
	return load(ctx, tx, id)
}
