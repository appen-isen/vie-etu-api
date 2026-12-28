package clubs

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"appen/vie-etu-api/internal/identity"
)

// Refus de la gestion du club par son président.
var (
	ErrNotPresident  = errors.New("présidence du club requise")
	ErrNotStaff      = errors.New("équipe du club requise")
	ErrNoMember      = errors.New("membre introuvable dans ce club")
	ErrTransferFirst = errors.New("transmettre d'abord la présidence")
)

// logos reprend la liste fermée de la base : aucune URL externe.
var logos = map[string]bool{"": true, "🌱": true, "🦊": true, "🐳": true, "🦉": true, "🌙": true, "🌻": true}

// Update porte les champs de fiche modifiables par le président. Le nom
// reste celui accepté par APPEN lors de l'intégration.
type Update struct {
	Logo, Description, Activity *string
}

// Validate refuse une modification vide ou hors bornes.
func (u Update) Validate() error {
	if u.Logo == nil && u.Description == nil && u.Activity == nil {
		return ErrInvalid
	}
	if u.Logo != nil && !logos[*u.Logo] {
		return ErrInvalid
	}
	if u.Description != nil && (utf8.RuneCountInString(*u.Description) > 1000 || strings.ContainsRune(*u.Description, 0)) {
		return ErrInvalid
	}
	if u.Activity != nil && (utf8.RuneCountInString(*u.Activity) > 200 || strings.ContainsRune(*u.Activity, 0)) {
		return ErrInvalid
	}
	return nil
}

func record(ctx context.Context, tx pgx.Tx, actor, club string, subject *string, action, note, requestID string) error {
	_, err := tx.Exec(ctx, `INSERT INTO studysen.club_events (actor_id, club_id, subject_id, action, note, request_id)
		VALUES ($1, $2, $3, $4, $5, $6)`, actor, club, subject, action, note, requestID)
	return err
}

// presidentOf vérifie la permission sur un club actif puis verrouille la
// ligne de l'acteur, pour sérialiser les changements d'équipe concurrents.
func presidentOf(ctx context.Context, tx pgx.Tx, clubID, userID string, p Permission) error {
	if !uuid.MatchString(clubID) {
		return ErrInvalid
	}
	active, err := Active(ctx, tx, clubID)
	if err != nil {
		return err
	}
	if !active {
		return ErrNotFound
	}
	if _, err := tx.Exec(ctx, `SELECT FROM studysen.club_members WHERE club_id = $1 AND user_id = $2 FOR UPDATE`,
		clubID, userID); err != nil {
		return err
	}
	return require(ctx, tx, clubID, userID, p, ErrNotPresident)
}

// Edit applique la modification de fiche du président.
func Edit(ctx context.Context, tx pgx.Tx, presidentID, clubID, requestID string, u Update) error {
	if err := u.Validate(); err != nil {
		return err
	}
	if err := presidentOf(ctx, tx, clubID, presidentID, ManageProfile); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE studysen.clubs SET logo = COALESCE($2, logo),
		description = COALESCE($3, description), activity = COALESCE($4, activity) WHERE id = $1`,
		clubID, u.Logo, u.Description, u.Activity); err != nil {
		return err
	}
	return record(ctx, tx, presidentID, clubID, nil, "club.updated", "", requestID)
}

// Member est un membre du club vu par son équipe. Le rôle est le rôle
// effectif ; les noms suivent les paramètres de visibilité du titulaire.
type Member struct {
	ID            string     `json:"id"`
	Pseudonym     string     `json:"pseudonym"`
	Avatar        string     `json:"avatar"`
	Role          string     `json:"role"`
	MandateEndsAt *time.Time `json:"mandate_ends_at"`
	JoinedAt      string     `json:"joined_at"`
	FirstName     *string    `json:"first_name,omitempty"`
	LastName      *string    `json:"last_name,omitempty"`
}

// Members liste tous les membres pour l'équipe du club, staff d'abord.
func Members(ctx context.Context, tx pgx.Tx, staffID, clubID string) ([]Member, error) {
	if err := Require(ctx, tx, clubID, staffID, ViewMembers); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `
		SELECT u.id::text, COALESCE(u.pseudonym, ''), COALESCE(p.avatar, ''), `+effectiveRole+`,
			CASE WHEN m.mandate_ends_at > clock_timestamp() THEN m.mandate_ends_at END,
			to_char(m.joined_at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),
			CASE WHEN p.show_name THEN p.first_name END, CASE WHEN p.show_name THEN p.last_name END
		FROM studysen.club_members m
		JOIN studysen.users u ON u.id = m.user_id AND u.suspended_at IS NULL
		LEFT JOIN studysen.profiles p ON p.user_id = u.id
		WHERE m.club_id = $1
		ORDER BY `+roleOrder+`, u.pseudonym, u.id`, clubID)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Member])
	for i := range list {
		if list[i].MandateEndsAt != nil {
			utc := list[i].MandateEndsAt.UTC()
			list[i].MandateEndsAt = &utc
		}
	}
	return list, err
}

// target verrouille la ligne d'un autre membre du club.
func target(ctx context.Context, tx pgx.Tx, clubID, presidentID, userID string) (string, error) {
	if !uuid.MatchString(userID) {
		return "", ErrInvalid
	}
	if userID == presidentID {
		return "", ErrTransferFirst
	}
	var role string
	err := tx.QueryRow(ctx, `SELECT role FROM studysen.club_members WHERE club_id = $1 AND user_id = $2 FOR UPDATE`,
		clubID, userID).Scan(&role)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNoMember
	}
	return role, err
}

// maxMandate borne la durée d'un mandat de bureau : hypothèse du pilote.
const maxMandate = 2 * 366 * 24 * time.Hour

// Assignment est le rôle confié par le président, avec une échéance
// facultative. Un membre ordinaire n'a pas d'échéance.
type Assignment struct {
	Role   string
	EndsAt *time.Time
}

// Validate refuse un rôle inconnu, la présidence et une échéance passée,
// trop lointaine ou attachée au rôle de membre.
func (a Assignment) Validate(now time.Time) error {
	if !slices.Contains(assignable, a.Role) {
		return ErrInvalid
	}
	if a.EndsAt != nil && (a.Role == "member" || !a.EndsAt.After(now) || a.EndsAt.Sub(now) > maxMandate) {
		return ErrInvalid
	}
	return nil
}

// SetRole change le rôle d'un membre. La présidence ne s'attribue que par
// transmission ; le président ne change pas son propre rôle.
func SetRole(ctx context.Context, tx pgx.Tx, presidentID, clubID, userID, requestID string, a Assignment) (Member, error) {
	if err := a.Validate(time.Now()); err != nil {
		return Member{}, err
	}
	if err := presidentOf(ctx, tx, clubID, presidentID, ManageTeam); err != nil {
		return Member{}, err
	}
	previous, err := target(ctx, tx, clubID, presidentID, userID)
	if err != nil {
		return Member{}, err
	}
	var kind string
	if err := tx.QueryRow(ctx, `SELECT kind FROM studysen.clubs WHERE id = $1`, clubID).Scan(&kind); err != nil {
		return Member{}, err
	}
	if kind == "bde" && a.Role == "activity_manager" {
		return Member{}, ErrInvalid
	}
	if _, err := tx.Exec(ctx, `UPDATE studysen.club_members SET role = $3, mandate_ends_at = $4
		WHERE club_id = $1 AND user_id = $2`, clubID, userID, a.Role, a.EndsAt); err != nil {
		return Member{}, err
	}
	note := previous + " → " + a.Role
	if a.EndsAt != nil {
		note += " jusqu'au " + a.EndsAt.UTC().Format(time.RFC3339)
	}
	if err := record(ctx, tx, presidentID, clubID, &userID, "member.role_changed", note, requestID); err != nil {
		return Member{}, err
	}
	list, err := Members(ctx, tx, presidentID, clubID)
	for _, m := range list {
		if m.ID == userID {
			return m, err
		}
	}
	if err == nil {
		err = ErrNoMember
	}
	return Member{}, err
}

// leave termine l'adhésion et la délégation de prévalidation éventuelle :
// une délégation ne doit pas renaître si la personne revient au club.
func leave(ctx context.Context, tx pgx.Tx, actorID, clubID, userID string) error {
	if _, err := tx.Exec(ctx, `DELETE FROM studysen.club_members WHERE club_id = $1 AND user_id = $2`, clubID, userID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE studysen.hour_validators SET revoked_by = $3, revoked_at = clock_timestamp()
		WHERE club_id = $1 AND user_id = $2 AND revoked_at IS NULL`, clubID, userID, actorID)
	return err
}

// Remove retire un membre du club. Ses missions et heures sont conservées.
func Remove(ctx context.Context, tx pgx.Tx, presidentID, clubID, userID, requestID string) error {
	if err := presidentOf(ctx, tx, clubID, presidentID, ManageTeam); err != nil {
		return err
	}
	if _, err := target(ctx, tx, clubID, presidentID, userID); err != nil {
		return err
	}
	if err := leave(ctx, tx, presidentID, clubID, userID); err != nil {
		return err
	}
	return record(ctx, tx, presidentID, clubID, &userID, "member.removed", "", requestID)
}

// Leave permet à un membre de quitter le club. Le président transmet
// d'abord la présidence.
func Leave(ctx context.Context, tx pgx.Tx, userID, clubID, requestID string) error {
	if !uuid.MatchString(clubID) {
		return ErrInvalid
	}
	var role string
	err := tx.QueryRow(ctx, `SELECT role FROM studysen.club_members WHERE club_id = $1 AND user_id = $2 FOR UPDATE`,
		clubID, userID).Scan(&role)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNoMember
	}
	if err != nil {
		return err
	}
	if role == "president" {
		return ErrTransferFirst
	}
	if err := leave(ctx, tx, userID, clubID, userID); err != nil {
		return err
	}
	return record(ctx, tx, userID, clubID, &userID, "member.left", "", requestID)
}

// TransferPresidency transmet la présidence à un membre du club, après une
// authentification récente. Le président sortant redevient membre.
func TransferPresidency(ctx context.Context, tx pgx.Tx, s identity.Session, clubID, successorID, requestID string) error {
	if err := s.RequireRecent(); err != nil {
		return err
	}
	if err := presidentOf(ctx, tx, clubID, s.UserID, ManageTeam); err != nil {
		return err
	}
	if _, err := target(ctx, tx, clubID, s.UserID, successorID); err != nil {
		return err
	}
	// L'index unique impose de libérer la présidence avant de l'attribuer.
	if _, err := tx.Exec(ctx, `UPDATE studysen.club_members SET role = 'member' WHERE club_id = $1 AND user_id = $2`,
		clubID, s.UserID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE studysen.club_members SET role = 'president', mandate_ends_at = NULL
		WHERE club_id = $1 AND user_id = $2`, clubID, successorID); err != nil {
		return err
	}
	return record(ctx, tx, s.UserID, clubID, &successorID, "presidency.transferred", "", requestID)
}
