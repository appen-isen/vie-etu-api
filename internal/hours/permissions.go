package hours

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"appen/vie-etu-api/internal/clubs"
)

// PrevalidateHours s'ajoute aux permissions de club du président et des
// délégués explicites : elle ne découle d'aucun autre rôle.
const PrevalidateHours clubs.Permission = "club.hours.prevalidate"

// ClubPermissions résume le rôle effectif et les permissions du titulaire
// dans un club ou au BDE. Ces données servent l'affichage du client :
// chaque route revérifie le droit dans sa transaction, avec la même règle.
type ClubPermissions struct {
	ClubID        string             `json:"club_id"`
	ClubName      string             `json:"club_name"`
	Kind          string             `json:"kind"`
	Role          string             `json:"role"`
	MandateEndsAt *time.Time         `json:"mandate_ends_at"`
	Permissions   []clubs.Permission `json:"permissions"`
}

// Permissions est la carte des rôles du titulaire. Aucun rôle global n'est
// déduit d'un rôle de club, et inversement.
type Permissions struct {
	Clubs          []ClubPermissions `json:"clubs"`
	SchoolCampuses []string          `json:"school_agent_campuses"`
}

// Roles calcule les permissions depuis les relations persistées : équipe du
// club, fonctions en cours, délégations actives et habilitations scolaires.
func Roles(ctx context.Context, tx pgx.Tx, userID string) (Permissions, error) {
	var p Permissions
	memberships, err := clubs.Mine(ctx, tx, userID)
	if err != nil {
		return p, err
	}
	p.Clubs = make([]ClubPermissions, len(memberships))
	for i, m := range memberships {
		c := ClubPermissions{ClubID: m.ClubID, ClubName: m.ClubName, Kind: m.Kind, Role: m.Role,
			MandateEndsAt: m.MandateEndsAt, Permissions: clubs.Grants(m.Role)}
		ok, err := canValidate(ctx, tx, m.ClubID, userID)
		if err != nil {
			return p, err
		}
		if ok {
			c.Permissions = append(c.Permissions, PrevalidateHours)
		}
		p.Clubs[i] = c
	}
	rows, err := tx.Query(ctx, `SELECT campus_id::text FROM studysen.school_agents
		WHERE user_id = $1 AND revoked_at IS NULL ORDER BY campus_id`, userID)
	if err != nil {
		return p, err
	}
	p.SchoolCampuses, err = pgx.CollectRows(rows, pgx.RowTo[string])
	return p, err
}
