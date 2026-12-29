// Package missions confie les missions des clubs à leurs membres.
package missions

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"appen/vie-etu-api/internal/clubs"
)

// Refus métier indépendants du transport HTTP.
var (
	ErrInvalid   = errors.New("mission invalide")
	ErrNotMember = errors.New("adhésion au club requise")
)

// Bornes documentées dans la page « Module Missions et heures » de la
// documentation des mainteneurs : hypothèses du pilote.
const (
	maxReferenceMinutes = 6000
	maxTitle            = 120
	maxDescription      = 1000
)

var uuid = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// Input est la mission demandée par l'équipe du club.
type Input struct {
	AssigneeID       string
	Title            string
	Description      string
	ReferenceMinutes int
}

// Validate borne les champs avant l'ouverture d'une transaction.
func (in Input) Validate() error {
	title := strings.TrimSpace(in.Title)
	if !uuid.MatchString(in.AssigneeID) || title == "" || utf8.RuneCountInString(in.Title) > maxTitle ||
		strings.IndexFunc(in.Title, unicode.IsControl) >= 0 ||
		utf8.RuneCountInString(in.Description) > maxDescription || strings.ContainsRune(in.Description, 0) ||
		in.ReferenceMinutes < 1 || in.ReferenceMinutes > maxReferenceMinutes {
		return ErrInvalid
	}
	return nil
}

// Mission est la vue partagée par l'attributaire et l'équipe du club. La
// déclaration vivante, s'il y en a une, résume l'avancement.
type Mission struct {
	ID                string  `json:"id"`
	ClubID            string  `json:"club_id"`
	ClubName          string  `json:"club_name"`
	Title             string  `json:"title"`
	Description       string  `json:"description"`
	ReferenceMinutes  int     `json:"reference_minutes"`
	AssigneeID        string  `json:"assignee_id"`
	AssigneePseudonym string  `json:"assignee_pseudonym"`
	CreatedAt         string  `json:"created_at"`
	DeclarationID     *string `json:"declaration_id"`
	DeclarationStatus *string `json:"declaration_status"`
}

const missionSelect = `
	SELECT m.id::text, m.club_id::text, c.name, m.title, m.description, m.reference_minutes,
		u.id::text, u.pseudonym,
		to_char(m.created_at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),
		d.id::text, d.status
	FROM studysen.missions m
	JOIN studysen.clubs c ON c.id = m.club_id
	JOIN studysen.users u ON u.id = m.assignee_id
	LEFT JOIN studysen.hour_declarations d ON d.mission_id = m.id
		AND d.status NOT IN ('refused', 'cancelled')
`

func collect(rows pgx.Rows) ([]Mission, error) {
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Mission])
}

// Assign crée la mission d'un membre du club. Seuls les rôles disposant de
// club.missions.assign confient des missions, dans leur propre club.
func Assign(ctx context.Context, tx pgx.Tx, staffID, clubID, requestID string, in Input) (Mission, error) {
	var m Mission
	if !uuid.MatchString(clubID) {
		return m, clubs.ErrInvalid
	}
	if err := in.Validate(); err != nil {
		return m, err
	}
	// Un club désactivé est introuvable, comme dans l'annuaire.
	active, err := clubs.Active(ctx, tx, clubID)
	if err != nil {
		return m, err
	}
	if !active {
		return m, clubs.ErrNotFound
	}
	if err := clubs.Require(ctx, tx, clubID, staffID, clubs.AssignMissions); err != nil {
		return m, err
	}
	var member bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT FROM studysen.club_members cm
			JOIN studysen.users u ON u.id = cm.user_id AND u.suspended_at IS NULL AND u.pseudonym IS NOT NULL
			WHERE cm.club_id = $1 AND cm.user_id = $2)`, clubID, in.AssigneeID).Scan(&member); err != nil {
		return m, err
	}
	if !member {
		return m, ErrNotMember
	}
	var id string
	if err := tx.QueryRow(ctx, `
		INSERT INTO studysen.missions (club_id, assignee_id, title, description, reference_minutes, assigned_by)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING id::text`,
		clubID, in.AssigneeID, strings.TrimSpace(in.Title), in.Description, in.ReferenceMinutes, staffID).Scan(&id); err != nil {
		return m, err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO studysen.hour_events (actor_id, club_id, subject_id, resource_id, action, request_id)
		VALUES ($1, $2, $3, $4, 'mission.assigned', $5)`, staffID, clubID, in.AssigneeID, id, requestID); err != nil {
		return m, err
	}
	rows, err := tx.Query(ctx, missionSelect+` WHERE m.id = $1`, id)
	if err != nil {
		return m, err
	}
	list, err := collect(rows)
	if err != nil {
		return m, err
	}
	return list[0], nil
}

// ForClub liste les missions du club pour ceux qui les confient, récentes d'abord.
func ForClub(ctx context.Context, tx pgx.Tx, staffID, clubID string) ([]Mission, error) {
	if !uuid.MatchString(clubID) {
		return nil, clubs.ErrInvalid
	}
	if err := clubs.Require(ctx, tx, clubID, staffID, clubs.AssignMissions); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, missionSelect+`
		WHERE m.club_id = $1 ORDER BY m.created_at DESC, m.id DESC`, clubID)
	if err != nil {
		return nil, err
	}
	return collect(rows)
}

// Mine liste les missions attribuées au titulaire, tous clubs confondus.
func Mine(ctx context.Context, tx pgx.Tx, userID string) ([]Mission, error) {
	rows, err := tx.Query(ctx, missionSelect+`
		WHERE m.assignee_id = $1 ORDER BY m.created_at DESC, m.id DESC`, userID)
	if err != nil {
		return nil, err
	}
	return collect(rows)
}
