// Package platform porte l'administration globale APPEN : mandat unique,
// intégration des clubs et désactivation. Ce rôle ne confère aucun droit
// sur les heures, les adhésions ou les contenus privés.
package platform

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"appen/vie-etu-api/internal/clubs"
	"appen/vie-etu-api/internal/identity"
	"appen/vie-etu-api/internal/profiles"
)

// Refus métier indépendants du transport HTTP.
var (
	ErrInvalid      = errors.New("demande d'intégration invalide")
	ErrNotFound     = errors.New("demande d'intégration introuvable")
	ErrNotAdmin     = errors.New("administrateur global requis")
	ErrClosed       = errors.New("demande d'intégration clôturée")
	ErrNameTaken    = errors.New("nom de club déjà utilisé")
	ErrSelfDecision = errors.New("décision sur sa propre demande interdite")
	ErrDeactivated  = errors.New("club déjà désactivé")
	ErrActive       = errors.New("club déjà actif")
	ErrBDEExists    = errors.New("BDE déjà présent ou demandé sur ce campus")
	ErrExists       = errors.New("référentiel déjà présent")
)

var uuid = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

const queueLimit = 200

// Integration est la fiche proposée par le porteur du futur club.
type Integration struct {
	Name, Description, Activity string
	// Kind vaut club ou bde ; un seul BDE actif par campus.
	Kind string
}

// Validate borne les champs avant l'ouverture d'une transaction.
func (in Integration) Validate() error {
	if (in.Kind != "club" && in.Kind != "bde") || strings.TrimSpace(in.Name) == "" || utf8.RuneCountInString(in.Name) > 100 ||
		strings.IndexFunc(in.Name, unicode.IsControl) >= 0 ||
		utf8.RuneCountInString(in.Description) > 1000 || strings.ContainsRune(in.Description, 0) ||
		utf8.RuneCountInString(in.Activity) > 200 || strings.ContainsRune(in.Activity, 0) {
		return ErrInvalid
	}
	return nil
}

// ValidateNote borne les motifs libres.
func ValidateNote(s string) error {
	if utf8.RuneCountInString(s) > 500 || strings.ContainsRune(s, 0) {
		return ErrInvalid
	}
	return nil
}

// ValidateReason exige un motif non vide et borné.
func ValidateReason(s string) error {
	if strings.TrimSpace(s) == "" {
		return ErrInvalid
	}
	return ValidateNote(s)
}

// Request est la vue du demandeur sur sa demande.
type Request struct {
	ID          string  `json:"id"`
	CampusID    string  `json:"campus_id"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Activity    string  `json:"activity"`
	Kind        string  `json:"kind"`
	Status      string  `json:"status"`
	Note        string  `json:"note"`
	ClubID      *string `json:"club_id"`
	CreatedAt   string  `json:"created_at"`
	DecidedAt   *string `json:"decided_at"`
}

// Queued ajoute le contact du club pour l'administrateur.
type Queued struct {
	Request
	RequesterID        string `json:"requester_id"`
	RequesterPseudonym string `json:"requester_pseudonym"`
}

func stamp(column string) string {
	return "to_char(" + column + ` AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"')`
}

var requestSelect = `
	SELECT r.id::text, r.campus_id::text, r.name, r.description, r.activity, r.kind, r.status, r.note,
		r.club_id::text, ` + stamp("r.created_at") + `, ` + stamp("r.decided_at") + `,
		u.id::text, COALESCE(u.pseudonym, '')
	FROM studysen.club_integration_requests r
	JOIN studysen.users u ON u.id = r.requester_id
`

func collect(rows pgx.Rows) ([]Queued, error) {
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Queued, error) {
		var q Queued
		r := &q.Request
		err := row.Scan(&r.ID, &r.CampusID, &r.Name, &r.Description, &r.Activity, &r.Kind, &r.Status, &r.Note,
			&r.ClubID, &r.CreatedAt, &r.DecidedAt, &q.RequesterID, &q.RequesterPseudonym)
		return q, err
	})
}

func load(ctx context.Context, tx pgx.Tx, id string) (Queued, error) {
	rows, err := tx.Query(ctx, requestSelect+` WHERE r.id = $1`, id)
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

func record(ctx context.Context, tx pgx.Tx, actor, action, resource string, subject *string, note, requestID string) error {
	_, err := tx.Exec(ctx, `INSERT INTO studysen.platform_events (actor_id, action, resource_id, subject_id, note, request_id)
		VALUES ($1, $2, $3, $4, $5, $6)`, actor, action, resource, subject, note, requestID)
	return err
}

// IsAdmin indique si le titulaire détient le mandat global actif.
func IsAdmin(ctx context.Context, tx pgx.Tx, userID string) (bool, error) {
	var ok bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM studysen.platform_admins a
		JOIN studysen.users u ON u.id = a.user_id AND u.suspended_at IS NULL
		WHERE a.user_id = $1 AND a.ended_at IS NULL)`, userID).Scan(&ok)
	return ok, err
}

func requireAdmin(ctx context.Context, tx pgx.Tx, userID string) error {
	ok, err := IsAdmin(ctx, tx, userID)
	if err == nil && !ok {
		err = ErrNotAdmin
	}
	return err
}

// Submit dépose une demande d'intégration pour le campus attesté du
// demandeur. Un nom déjà pris par un club ou une demande ouverte est refusé.
func Submit(ctx context.Context, tx pgx.Tx, userID, requestID string, in Integration) (Request, error) {
	if err := in.Validate(); err != nil {
		return Request{}, err
	}
	me, err := profiles.Me(ctx, tx, userID)
	if err != nil {
		return Request{}, err
	}
	if me.OnboardingRequired {
		return Request{}, profiles.ErrOnboarding
	}
	if me.Affiliation == nil {
		return Request{}, profiles.ErrVerification
	}
	name := strings.TrimSpace(in.Name)
	var taken bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM studysen.clubs WHERE lower(name) = lower($1))`,
		name).Scan(&taken); err != nil {
		return Request{}, err
	}
	if taken {
		return Request{}, ErrNameTaken
	}
	if in.Kind == "bde" {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM studysen.clubs
			WHERE campus_id = $1 AND kind = 'bde' AND deactivated_at IS NULL)`, me.Affiliation.CampusID).Scan(&exists); err != nil {
			return Request{}, err
		}
		if exists {
			return Request{}, ErrBDEExists
		}
	}
	var id string
	err = tx.QueryRow(ctx, `INSERT INTO studysen.club_integration_requests (requester_id, campus_id, name, description, activity, kind)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING id::text`,
		userID, me.Affiliation.CampusID, name, in.Description, in.Activity, in.Kind).Scan(&id)
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "23505" {
		switch pgErr.ConstraintName {
		case "integration_open_name":
			return Request{}, ErrNameTaken
		case "integration_open_bde":
			return Request{}, ErrBDEExists
		}
	}
	if err != nil {
		return Request{}, err
	}
	if err := record(ctx, tx, userID, "integration.requested", id, nil, "", requestID); err != nil {
		return Request{}, err
	}
	q, err := load(ctx, tx, id)
	return q.Request, err
}

// Mine liste les requêtes du titulaire, récentes d'abord.
func Mine(ctx context.Context, tx pgx.Tx, userID string) ([]Request, error) {
	rows, err := tx.Query(ctx, requestSelect+` WHERE r.requester_id = $1 ORDER BY r.created_at DESC, r.id DESC`, userID)
	if err != nil {
		return nil, err
	}
	list, err := collect(rows)
	out := make([]Request, len(list))
	for i, q := range list {
		out[i] = q.Request
	}
	return out, err
}

// Withdraw retire une demande encore en attente. L'historique est conservé.
func Withdraw(ctx context.Context, tx pgx.Tx, userID, id, requestID string) error {
	if !uuid.MatchString(id) {
		return ErrInvalid
	}
	tag, err := tx.Exec(ctx, `UPDATE studysen.club_integration_requests SET status = 'withdrawn'
		WHERE id = $1 AND requester_id = $2 AND status = 'pending'`, id, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM studysen.club_integration_requests
			WHERE id = $1 AND requester_id = $2)`, id, userID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return ErrNotFound
		}
		return ErrClosed
	}
	return record(ctx, tx, userID, "integration.withdrawn", id, nil, "", requestID)
}

// Queue liste les requêtes d'un état donné pour l'administrateur global,
// les plus anciennes d'abord.
func Queue(ctx context.Context, tx pgx.Tx, adminID, status string) ([]Queued, error) {
	switch status {
	case "pending", "accepted", "refused", "withdrawn":
	default:
		return nil, ErrInvalid
	}
	if err := requireAdmin(ctx, tx, adminID); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, requestSelect+` WHERE r.status = $1 ORDER BY r.created_at, r.id LIMIT $2`,
		status, queueLimit)
	if err != nil {
		return nil, err
	}
	return collect(rows)
}

// Decision est la décision de l'administrateur sur une demande.
type Decision struct {
	Action string
	Note   string
}

// Decide accepte ou refuse une demande en attente. L'acceptation crée le
// club et nomme le demandeur président, dans la même transaction.
func Decide(ctx context.Context, tx pgx.Tx, adminID, id, requestID string, d Decision) (Queued, error) {
	if (d.Action != "accept" && d.Action != "refuse") || ValidateNote(d.Note) != nil ||
		(d.Action == "refuse" && strings.TrimSpace(d.Note) == "") || !uuid.MatchString(id) {
		return Queued{}, ErrInvalid
	}
	if err := requireAdmin(ctx, tx, adminID); err != nil {
		return Queued{}, err
	}
	var requester, campus, name, description, activity, kind, status string
	var active bool
	err := tx.QueryRow(ctx, `SELECT r.requester_id::text, r.campus_id::text, r.name, r.description, r.activity, r.kind,
			r.status, u.suspended_at IS NULL
		FROM studysen.club_integration_requests r JOIN studysen.users u ON u.id = r.requester_id
		WHERE r.id = $1 FOR UPDATE OF r`, id).Scan(&requester, &campus, &name, &description, &activity, &kind, &status, &active)
	if errors.Is(err, pgx.ErrNoRows) {
		return Queued{}, ErrNotFound
	}
	if err != nil {
		return Queued{}, err
	}
	if requester == adminID {
		return Queued{}, ErrSelfDecision
	}
	if status != "pending" {
		return Queued{}, ErrClosed
	}
	if d.Action == "refuse" {
		if _, err := tx.Exec(ctx, `UPDATE studysen.club_integration_requests SET status = 'refused', note = $2,
			decided_by = $3, decided_at = clock_timestamp() WHERE id = $1`, id, d.Note, adminID); err != nil {
			return Queued{}, err
		}
		if err := record(ctx, tx, adminID, "integration.refused", id, &requester, d.Note, requestID); err != nil {
			return Queued{}, err
		}
		return load(ctx, tx, id)
	}
	if !active {
		return Queued{}, ErrClosed
	}
	var clubID string
	err = tx.QueryRow(ctx, `INSERT INTO studysen.clubs (name, description, activity, campus_id, kind)
		VALUES ($1, $2, $3, $4, $5) RETURNING id::text`, name, description, activity, campus, kind).Scan(&clubID)
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "23505" {
		if pgErr.ConstraintName == "campus_single_bde" {
			return Queued{}, ErrBDEExists
		}
		return Queued{}, ErrNameTaken
	}
	if err != nil {
		return Queued{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO studysen.club_members (club_id, user_id, role) VALUES ($1, $2, 'president')`,
		clubID, requester); err != nil {
		return Queued{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE studysen.club_integration_requests SET status = 'accepted', note = $2,
		decided_by = $3, decided_at = clock_timestamp(), club_id = $4 WHERE id = $1`, id, d.Note, adminID, clubID); err != nil {
		return Queued{}, err
	}
	if err := record(ctx, tx, adminID, "integration.accepted", id, &requester, d.Note, requestID); err != nil {
		return Queued{}, err
	}
	return load(ctx, tx, id)
}

// Deactivate retire un club de l'annuaire avec un motif. Ses membres, ses
// missions et les heures déjà créditées sont conservés.
func Deactivate(ctx context.Context, tx pgx.Tx, adminID, clubID, requestID, reason string) error {
	if !uuid.MatchString(clubID) || ValidateReason(reason) != nil {
		return ErrInvalid
	}
	if err := requireAdmin(ctx, tx, adminID); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `UPDATE studysen.clubs SET deactivated_at = clock_timestamp(), deactivated_by = $2,
		deactivation_reason = $3 WHERE id = $1 AND deactivated_at IS NULL`, clubID, adminID, reason)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM studysen.clubs WHERE id = $1)`, clubID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return clubs.ErrNotFound
		}
		return ErrDeactivated
	}
	return record(ctx, tx, adminID, "club.deactivated", clubID, nil, reason, requestID)
}

// Reactivate remet un club désactivé dans l'annuaire, avec un motif. Ses
// membres et son équipe retrouvent leurs droits tels qu'ils étaient.
func Reactivate(ctx context.Context, tx pgx.Tx, adminID, clubID, requestID, reason string) error {
	if !uuid.MatchString(clubID) || ValidateReason(reason) != nil {
		return ErrInvalid
	}
	if err := requireAdmin(ctx, tx, adminID); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `UPDATE studysen.clubs SET deactivated_at = NULL, deactivated_by = NULL,
		deactivation_reason = NULL WHERE id = $1 AND deactivated_at IS NOT NULL`, clubID)
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "23505" && pgErr.ConstraintName == "campus_single_bde" {
		return ErrBDEExists
	}
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM studysen.clubs WHERE id = $1)`, clubID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return clubs.ErrNotFound
		}
		return ErrActive
	}
	return record(ctx, tx, adminID, "club.reactivated", clubID, nil, reason, requestID)
}

// Transfer passe le mandat global à un successeur attesté, en une seule
// transaction, après une authentification récente du titulaire sortant.
func Transfer(ctx context.Context, tx pgx.Tx, s identity.Session, successorID, requestID string) error {
	if !uuid.MatchString(successorID) || successorID == s.UserID {
		return ErrInvalid
	}
	if err := s.RequireRecent(); err != nil {
		return err
	}
	var mandate string
	err := tx.QueryRow(ctx, `SELECT id::text FROM studysen.platform_admins
		WHERE user_id = $1 AND ended_at IS NULL FOR UPDATE`, s.UserID).Scan(&mandate)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotAdmin
	}
	if err != nil {
		return err
	}
	var eligible bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM studysen.users u
		JOIN studysen.active_affiliations a ON a.user_id = u.id
		WHERE u.id = $1 AND u.suspended_at IS NULL AND u.pseudonym IS NOT NULL)`, successorID).Scan(&eligible); err != nil {
		return err
	}
	if !eligible {
		return ErrInvalid
	}
	if _, err := tx.Exec(ctx, `UPDATE studysen.platform_admins SET ended_at = clock_timestamp(), ended_by = $2
		WHERE id = $1`, mandate, s.UserID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO studysen.platform_admins (user_id, granted_by) VALUES ($1, $2)`,
		successorID, s.UserID); err != nil {
		return err
	}
	return record(ctx, tx, s.UserID, "admin.transferred", mandate, &successorID, "", requestID)
}

// Reference est une entrée du référentiel des campus et promotions.
type Reference struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ValidateName borne le nom d'un campus ou d'une promotion.
func ValidateName(name string) error {
	if strings.TrimSpace(name) == "" || utf8.RuneCountInString(name) > 100 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return ErrInvalid
	}
	return nil
}

func insertReference(ctx context.Context, tx pgx.Tx, query string, args ...any) (string, error) {
	var id string
	err := tx.QueryRow(ctx, query, args...).Scan(&id)
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "23505" {
		return "", ErrExists
	}
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "23503" {
		return "", clubs.ErrNotFound
	}
	return id, err
}

// CreateCampus ajoute un campus participant. Réservé à l'administrateur global.
func CreateCampus(ctx context.Context, tx pgx.Tx, adminID, requestID, name string) (Reference, error) {
	if err := ValidateName(name); err != nil {
		return Reference{}, err
	}
	if err := requireAdmin(ctx, tx, adminID); err != nil {
		return Reference{}, err
	}
	name = strings.TrimSpace(name)
	id, err := insertReference(ctx, tx, `INSERT INTO studysen.campuses (name) VALUES ($1) RETURNING id::text`, name)
	if err != nil {
		return Reference{}, err
	}
	return Reference{id, name}, record(ctx, tx, adminID, "campus.created", id, nil, name, requestID)
}

// CreatePromotion ajoute une promotion à un campus déjà créé.
func CreatePromotion(ctx context.Context, tx pgx.Tx, adminID, campusID, requestID, name string) (Reference, error) {
	if !uuid.MatchString(campusID) || ValidateName(name) != nil {
		return Reference{}, ErrInvalid
	}
	if err := requireAdmin(ctx, tx, adminID); err != nil {
		return Reference{}, err
	}
	name = strings.TrimSpace(name)
	id, err := insertReference(ctx, tx, `INSERT INTO studysen.promotions (campus_id, name) VALUES ($1, $2) RETURNING id::text`,
		campusID, name)
	if err != nil {
		return Reference{}, err
	}
	return Reference{id, name}, record(ctx, tx, adminID, "promotion.created", id, nil, name, requestID)
}
