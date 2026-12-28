package social

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"appen/vie-etu-api/internal/platform"
)

// maxRole borne la durée d'une responsabilité de campus ou de promotion.
const maxRole = 2 * 366 * 24 * time.Hour

// ScopedRole est une responsabilité de campus (modération) ou de promotion
// (modération, délégué, suppléant).
type ScopedRole struct {
	ID          string     `json:"id"`
	UserID      string     `json:"user_id"`
	Pseudonym   string     `json:"pseudonym"`
	Role        string     `json:"role"`
	CampusID    string     `json:"campus_id"`
	PromotionID *string    `json:"promotion_id"`
	EndsAt      *time.Time `json:"ends_at"`
	GrantedAt   string     `json:"granted_at"`
}

// active ne retient que les responsabilités ni révoquées ni échues.
const active = `r.revoked_at IS NULL AND (r.ends_at IS NULL OR r.ends_at > clock_timestamp())`

var roleSelect = `SELECT r.id::text, r.user_id::text, COALESCE(u.pseudonym, ''), r.role, r.campus_id::text,
		r.promotion_id::text, r.ends_at, ` + stamp("r.granted_at") + `
	FROM studysen.scoped_roles r JOIN studysen.users u ON u.id = r.user_id
	WHERE ` + active

func collectRoles(rows pgx.Rows) ([]ScopedRole, error) {
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[ScopedRole])
	for i := range list {
		if list[i].EndsAt != nil {
			utc := list[i].EndsAt.UTC()
			list[i].EndsAt = &utc
		}
	}
	return list, err
}

// Grant est la responsabilité confiée par l'administrateur global.
type Grant struct {
	UserID, Role, CampusID, PromotionID string
	EndsAt                              *time.Time
}

// Validate impose le bon périmètre à chaque rôle et une échéance plausible.
func (g Grant) Validate(now time.Time) error {
	if !uuid.MatchString(g.UserID) {
		return ErrInvalid
	}
	switch g.Role {
	case "campus_moderator":
		if !uuid.MatchString(g.CampusID) || g.PromotionID != "" {
			return ErrInvalid
		}
	case "class_moderator", "class_delegate", "class_deputy":
		if !uuid.MatchString(g.PromotionID) || g.CampusID != "" {
			return ErrInvalid
		}
	default:
		return ErrInvalid
	}
	if g.EndsAt != nil && (!g.EndsAt.After(now) || g.EndsAt.Sub(now) > maxRole) {
		return ErrInvalid
	}
	return nil
}

// AssignRole confie une responsabilité à un étudiant attesté sur ce campus
// ou dans cette promotion. L'administrateur ne s'attribue rien lui-même.
func AssignRole(ctx context.Context, tx pgx.Tx, adminID, requestID string, g Grant) (ScopedRole, error) {
	if err := g.Validate(time.Now()); err != nil {
		return ScopedRole{}, err
	}
	if g.UserID == adminID {
		return ScopedRole{}, ErrSelfReview
	}
	if admin, err := platform.IsAdmin(ctx, tx, adminID); err != nil || !admin {
		if err == nil {
			err = platform.ErrNotAdmin
		}
		return ScopedRole{}, err
	}
	var campus string
	var eligible bool
	err := tx.QueryRow(ctx, `
		SELECT a.campus_id::text, CASE WHEN $2 = '' THEN a.campus_id::text = $3 ELSE a.promotion_id::text = $2 END
		FROM studysen.active_affiliations a JOIN studysen.users u ON u.id = a.user_id AND u.suspended_at IS NULL
		WHERE a.user_id = $1`, g.UserID, g.PromotionID, g.CampusID).Scan(&campus, &eligible)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !eligible) {
		return ScopedRole{}, ErrInvalid
	}
	if err != nil {
		return ScopedRole{}, err
	}
	var promotion *string
	if g.PromotionID != "" {
		promotion = &g.PromotionID
	}
	var id string
	err = tx.QueryRow(ctx, `INSERT INTO studysen.scoped_roles (user_id, role, campus_id, promotion_id, granted_by, ends_at)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING id::text`, g.UserID, g.Role, campus, promotion, adminID, g.EndsAt).Scan(&id)
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "23505" {
		return ScopedRole{}, ErrRoleExists
	}
	if err != nil {
		return ScopedRole{}, err
	}
	if err := record(ctx, tx, adminID, "role.granted", id, &g.UserID, g.Role, requestID); err != nil {
		return ScopedRole{}, err
	}
	rows, err := tx.Query(ctx, roleSelect+` AND r.id = $1`, id)
	if err != nil {
		return ScopedRole{}, err
	}
	list, err := collectRoles(rows)
	if err != nil {
		return ScopedRole{}, err
	}
	return list[0], nil
}

// RevokeRole retire une responsabilité. Le retrait est idempotent.
func RevokeRole(ctx context.Context, tx pgx.Tx, adminID, id, requestID string) error {
	if !uuid.MatchString(id) {
		return ErrInvalid
	}
	if admin, err := platform.IsAdmin(ctx, tx, adminID); err != nil || !admin {
		if err == nil {
			err = platform.ErrNotAdmin
		}
		return err
	}
	var subject string
	err := tx.QueryRow(ctx, `UPDATE studysen.scoped_roles SET revoked_by = $2, revoked_at = clock_timestamp()
		WHERE id = $1 AND revoked_at IS NULL RETURNING user_id::text`, id, adminID).Scan(&subject)
	if errors.Is(err, pgx.ErrNoRows) {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM studysen.scoped_roles WHERE id = $1)`, id).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return ErrNotFound
		}
		return nil
	}
	if err != nil {
		return err
	}
	return record(ctx, tx, adminID, "role.revoked", id, &subject, "", requestID)
}

// ListRoles liste les responsabilités actives pour l'administrateur global.
func ListRoles(ctx context.Context, tx pgx.Tx, adminID string) ([]ScopedRole, error) {
	if admin, err := platform.IsAdmin(ctx, tx, adminID); err != nil || !admin {
		if err == nil {
			err = platform.ErrNotAdmin
		}
		return nil, err
	}
	rows, err := tx.Query(ctx, roleSelect+` ORDER BY r.campus_id, r.role, r.granted_at LIMIT 500`)
	if err != nil {
		return nil, err
	}
	return collectRoles(rows)
}

// MyRoles liste les responsabilités actives du titulaire.
func MyRoles(ctx context.Context, tx pgx.Tx, userID string) ([]ScopedRole, error) {
	rows, err := tx.Query(ctx, roleSelect+` AND r.user_id = $1 ORDER BY r.campus_id, r.role`, userID)
	if err != nil {
		return nil, err
	}
	return collectRoles(rows)
}
