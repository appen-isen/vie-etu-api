// Package clubs expose l'annuaire des clubs et la composition de leurs équipes.
package clubs

import (
	"context"
	"errors"
	"regexp"

	"github.com/jackc/pgx/v5"
)

// ErrNotFound ne révèle pas si le club existe.
var ErrNotFound = errors.New("club introuvable")

// ErrInvalid refuse un identifiant mal formé avant la requête SQL.
var ErrInvalid = errors.New("club invalide")

var uuid = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// Club est la fiche publique du club, sans données de candidature.
type Club struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Logo        string `json:"logo"`
	Description string `json:"description"`
	Activity    string `json:"activity"`
	CampusID    string `json:"campus_id"`
	Kind        string `json:"kind"`
	MemberCount int    `json:"member_count"`
}

// TeamMember est un membre de l'équipe officielle. Les noms ne sont
// divulgués que si le titulaire l'a autorisé dans son profil.
type TeamMember struct {
	ID        string  `json:"id"`
	Pseudonym string  `json:"pseudonym"`
	Avatar    string  `json:"avatar"`
	Role      string  `json:"role"`
	FirstName *string `json:"first_name,omitempty"`
	LastName  *string `json:"last_name,omitempty"`
}

// Detail ajoute l'équipe officielle à la fiche du club.
type Detail struct {
	Club
	Team []TeamMember `json:"team"`
}

// List retourne les clubs actifs triés par nom. Le volume reste borné par le
// référentiel provisionné par l'opérateur.
func List(ctx context.Context, tx pgx.Tx) ([]Club, error) {
	rows, err := tx.Query(ctx, `
		SELECT c.id::text, c.name, c.logo, c.description, c.activity, c.campus_id::text, c.kind,
			(SELECT count(*) FROM studysen.club_members m WHERE m.club_id = c.id)
		FROM studysen.clubs c WHERE c.deactivated_at IS NULL ORDER BY c.kind, c.name, c.id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Club])
}

// Get charge la fiche et son équipe officielle. Un club sans équipe expose
// une liste vide, pas une erreur.
func Get(ctx context.Context, tx pgx.Tx, id string) (Detail, error) {
	var d Detail
	if !uuid.MatchString(id) {
		return d, ErrInvalid
	}
	err := tx.QueryRow(ctx, `
		SELECT c.id::text, c.name, c.logo, c.description, c.activity, c.campus_id::text, c.kind,
			(SELECT count(*) FROM studysen.club_members m WHERE m.club_id = c.id)
		FROM studysen.clubs c WHERE c.id = $1 AND c.deactivated_at IS NULL`, id).Scan(
		&d.ID, &d.Name, &d.Logo, &d.Description, &d.Activity, &d.CampusID, &d.Kind, &d.MemberCount)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, ErrNotFound
	}
	if err != nil {
		return d, err
	}
	rows, err := tx.Query(ctx, `
		SELECT u.id::text, u.pseudonym, p.avatar,
			CASE WHEN p.show_name THEN p.first_name END,
			CASE WHEN p.show_name THEN p.last_name END, `+effectiveRole+`
		FROM studysen.club_members m
		JOIN studysen.users u ON u.id = m.user_id AND u.suspended_at IS NULL
		JOIN studysen.profiles p ON p.user_id = u.id
		WHERE m.club_id = $1 AND `+effectiveRole+` <> 'member'
		ORDER BY `+roleOrder+`,
			u.pseudonym`, id)
	if err != nil {
		return d, err
	}
	team, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (TeamMember, error) {
		var m TeamMember
		err := row.Scan(&m.ID, &m.Pseudonym, &m.Avatar, &m.FirstName, &m.LastName, &m.Role)
		return m, err
	})
	if err != nil {
		return d, err
	}
	d.Team = team
	return d, nil
}

// Active indique si le club existe et n'a pas été désactivé par
// l'administration globale. Un club désactivé n'accepte ni candidature ni
// nouvelle mission.
func Active(ctx context.Context, tx pgx.Tx, id string) (bool, error) {
	var ok bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM studysen.clubs WHERE id = $1 AND deactivated_at IS NULL)`,
		id).Scan(&ok)
	return ok, err
}

// Role retourne le rôle effectif du titulaire dans le club, ou une chaîne vide.
func Role(ctx context.Context, tx pgx.Tx, clubID, userID string) (string, error) {
	var role string
	err := tx.QueryRow(ctx, `
		SELECT `+effectiveRole+` FROM studysen.club_members m WHERE m.club_id = $1 AND m.user_id = $2`,
		clubID, userID).Scan(&role)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return role, err
}

// Roles retourne les clubs du titulaire indexés par club pour fusionner
// l'état « membre » dans l'annuaire sans requête par club.
func Roles(ctx context.Context, tx pgx.Tx, userID string) (map[string]string, error) {
	rows, err := tx.Query(ctx, `
		SELECT m.club_id::text, `+effectiveRole+` FROM studysen.club_members m WHERE m.user_id = $1`, userID)
	if err != nil {
		return nil, err
	}
	pairs, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct {
		ClubID string `db:"club_id"`
		Role   string `db:"role"`
	}])
	if err != nil {
		return nil, err
	}
	roles := make(map[string]string, len(pairs))
	for _, p := range pairs {
		roles[p.ClubID] = p.Role
	}
	return roles, nil
}

// Join enregistre l'adhésion acceptée. Un doublon conserve le rôle déjà présent.
func Join(ctx context.Context, tx pgx.Tx, clubID, userID string) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO studysen.club_members (club_id, user_id, role)
		VALUES ($1, $2, 'member') ON CONFLICT (club_id, user_id) DO NOTHING`, clubID, userID)
	return err
}
