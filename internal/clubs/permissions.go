package clubs

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// Permission est un droit granulaire, toujours évalué dans le périmètre
// d'un club ou du BDE. Aucune permission n'est globale.
type Permission string

// Permissions consommées par les routes. Les responsabilités sans module
// (événements, finances) n'ont pas encore de permission.
const (
	ManageProfile     Permission = "club.profile.manage"
	ManageTeam        Permission = "club.team.manage"
	ViewMembers       Permission = "club.members.view"
	ReviewMemberships Permission = "club.memberships.review"
	AssignMissions    Permission = "club.missions.assign"
	DelegateHours     Permission = "club.hours.delegate"
	PublishPosts      Permission = "club.posts.publish"
)

// grants est la matrice rôle → permissions, hypothèse du pilote documentée
// dans la page « Rôles et permissions » de la documentation des mainteneurs.
// La prévalidation des heures n'y figure pas : elle
// revient au président et aux délégués explicites (module hours).
var grants = map[string][]Permission{
	"president":             {ManageProfile, ManageTeam, ViewMembers, ReviewMemberships, AssignMissions, DelegateHours, PublishPosts},
	"vice_president":        {ViewMembers, ReviewMemberships, AssignMissions},
	"secretary":             {ViewMembers, ReviewMemberships},
	"treasurer":             {ViewMembers},
	"communication_manager": {ViewMembers, PublishPosts},
	"event_manager":         {ViewMembers},
	"activity_manager":      {ViewMembers, AssignMissions},
	"member":                {},
}

// Roles valides pour un changement de rôle par le président.
var assignable = []string{"vice_president", "secretary", "treasurer", "communication_manager",
	"event_manager", "activity_manager", "member"}

// effectiveRole ramène un mandat échu au rôle de membre, dans la requête
// même qui lit le rôle : aucun traitement différé n'est nécessaire.
const effectiveRole = `CASE WHEN m.mandate_ends_at IS NULL OR m.mandate_ends_at > clock_timestamp()
	THEN m.role ELSE 'member' END`

// roleOrder présente l'équipe dans l'ordre protocolaire.
const roleOrder = `array_position(ARRAY['president', 'vice_president', 'secretary', 'treasurer',
	'communication_manager', 'event_manager', 'activity_manager', 'member'], ` + effectiveRole + `)`

// Grants retourne les permissions d'un rôle effectif.
func Grants(role string) []Permission {
	return slices.Clone(grants[role])
}

// Can vérifie une permission du titulaire dans un club actif.
func Can(ctx context.Context, tx pgx.Tx, clubID, userID string, p Permission) (bool, error) {
	var role string
	err := tx.QueryRow(ctx, `SELECT `+effectiveRole+` FROM studysen.club_members m
		JOIN studysen.clubs c ON c.id = m.club_id AND c.deactivated_at IS NULL
		WHERE m.club_id = $1 AND m.user_id = $2`, clubID, userID).Scan(&role)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return slices.Contains(grants[role], p), nil
}

// require traduit une permission manquante en refus métier.
func require(ctx context.Context, tx pgx.Tx, clubID, userID string, p Permission, refusal error) error {
	if !uuid.MatchString(clubID) {
		return ErrInvalid
	}
	ok, err := Can(ctx, tx, clubID, userID, p)
	if err == nil && !ok {
		err = refusal
	}
	return err
}

// Require exige une permission ; ErrNotStaff sinon.
func Require(ctx context.Context, tx pgx.Tx, clubID, userID string, p Permission) error {
	return require(ctx, tx, clubID, userID, p, ErrNotStaff)
}

// Membership est l'appartenance du titulaire à un club ou au BDE.
type Membership struct {
	ClubID        string     `json:"club_id"`
	ClubName      string     `json:"club_name"`
	Kind          string     `json:"kind"`
	Role          string     `json:"role"`
	MandateEndsAt *time.Time `json:"mandate_ends_at"`
}

// Mine liste les appartenances du titulaire aux clubs actifs, avec le rôle
// effectif.
func Mine(ctx context.Context, tx pgx.Tx, userID string) ([]Membership, error) {
	rows, err := tx.Query(ctx, `SELECT c.id::text, c.name, c.kind, `+effectiveRole+`,
			CASE WHEN m.mandate_ends_at > clock_timestamp() THEN m.mandate_ends_at END
		FROM studysen.club_members m JOIN studysen.clubs c ON c.id = m.club_id AND c.deactivated_at IS NULL
		WHERE m.user_id = $1 ORDER BY c.kind, c.name, c.id`, userID)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Membership])
	for i := range list {
		if list[i].MandateEndsAt != nil {
			utc := list[i].MandateEndsAt.UTC()
			list[i].MandateEndsAt = &utc
		}
	}
	return list, err
}
