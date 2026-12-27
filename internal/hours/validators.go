package hours

import (
	"context"

	"github.com/jackc/pgx/v5"

	"appen/vie-etu-api/internal/clubs"
)

// canValidate réserve la prévalidation au président du club et aux membres
// qu'il a explicitement délégués. Un départ du club interrompt la délégation.
func canValidate(ctx context.Context, tx pgx.Tx, clubID, userID string) (bool, error) {
	var ok bool
	err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT FROM studysen.club_members m
			WHERE m.club_id = $1 AND m.user_id = $2 AND (m.role = 'president' OR EXISTS (
				SELECT FROM studysen.hour_validators v
				WHERE v.club_id = m.club_id AND v.user_id = m.user_id AND v.revoked_at IS NULL)))`,
		clubID, userID).Scan(&ok)
	return ok, err
}

// Validator est un membre délégué pour la prévalidation des heures.
type Validator struct {
	UserID    string `json:"user_id"`
	Pseudonym string `json:"pseudonym"`
	GrantedAt string `json:"granted_at"`
}

const validatorSelect = `
	SELECT v.user_id::text, COALESCE(u.pseudonym, ''),
		to_char(v.granted_at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"')
	FROM studysen.hour_validators v
	JOIN studysen.users u ON u.id = v.user_id
	JOIN studysen.club_members m ON m.club_id = v.club_id AND m.user_id = v.user_id
	WHERE v.club_id = $1 AND v.revoked_at IS NULL
`

// Validators liste les délégations actives du club pour ceux qui prévalident.
func Validators(ctx context.Context, tx pgx.Tx, validatorID, clubID string) ([]Validator, error) {
	if !uuid.MatchString(clubID) {
		return nil, clubs.ErrInvalid
	}
	ok, err := canValidate(ctx, tx, clubID, validatorID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrNotValidator
	}
	rows, err := tx.Query(ctx, validatorSelect+` ORDER BY v.granted_at, v.user_id`, clubID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Validator])
}

func president(ctx context.Context, tx pgx.Tx, clubID, userID string) error {
	if !uuid.MatchString(clubID) {
		return clubs.ErrInvalid
	}
	ok, err := clubs.Can(ctx, tx, clubID, userID, clubs.DelegateHours)
	if err == nil && !ok {
		err = ErrNotPresident
	}
	return err
}

// Grant délègue la prévalidation à un membre du club. L'opération est
// idempotente : une délégation active n'est ni dupliquée ni réécrite.
func Grant(ctx context.Context, tx pgx.Tx, presidentID, clubID, userID, requestID string) (Validator, error) {
	var v Validator
	if err := president(ctx, tx, clubID, presidentID); err != nil {
		return v, err
	}
	if !uuid.MatchString(userID) || userID == presidentID {
		return v, ErrInvalid
	}
	if err := isMember(ctx, tx, clubID, userID); err != nil {
		return v, err
	}
	tag, err := tx.Exec(ctx, `
		INSERT INTO studysen.hour_validators (club_id, user_id, granted_by) VALUES ($1, $2, $3)
		ON CONFLICT (club_id, user_id) WHERE revoked_at IS NULL DO NOTHING`, clubID, userID, presidentID)
	if err != nil {
		return v, err
	}
	if tag.RowsAffected() == 1 {
		if err := record(ctx, tx, event{presidentID, clubID, userID, clubID, "validator.granted", "", requestID}); err != nil {
			return v, err
		}
	}
	err = tx.QueryRow(ctx, validatorSelect+` AND v.user_id = $2`, clubID, userID).Scan(&v.UserID, &v.Pseudonym, &v.GrantedAt)
	return v, err
}

// Revoke retire une délégation active. L'historique reste dans le journal.
func Revoke(ctx context.Context, tx pgx.Tx, presidentID, clubID, userID, requestID string) error {
	if err := president(ctx, tx, clubID, presidentID); err != nil {
		return err
	}
	if !uuid.MatchString(userID) {
		return ErrInvalid
	}
	tag, err := tx.Exec(ctx, `
		UPDATE studysen.hour_validators SET revoked_by = $3, revoked_at = clock_timestamp()
		WHERE club_id = $1 AND user_id = $2 AND revoked_at IS NULL`, clubID, userID, presidentID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return record(ctx, tx, event{presidentID, clubID, userID, clubID, "validator.revoked", "", requestID})
}
