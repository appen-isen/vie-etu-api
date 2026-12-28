// Package identity vérifie les accès opaques et le cycle de vie du compte.
package identity

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"

	"github.com/jackc/pgx/v5"
)

// Les refus ne révèlent ni l'existence ni l'état du titulaire.
var (
	ErrInvalidProof = errors.New("preuve invalide")
	ErrRecentProof  = errors.New("authentification récente requise")
)

// Session représente le titulaire dans la transaction courante. Une
// continuation est limitée à l’onboarding, même après mise à jour du profil.
type Session struct {
	UserID       string
	Continuation bool
	recent       bool
	sessionID    string
}

// AccessHash exige le format canonique des secrets de 256 bits du pilote.
func AccessHash(token string) ([]byte, error) {
	raw, err := decodeSecret(token)
	if err != nil {
		return nil, err
	}
	hash := sha256.Sum256(raw)
	return hash[:], nil
}

func decodeSecret(token string) ([]byte, error) {
	if len(token) != 43 {
		return nil, ErrInvalidProof
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(raw) != 32 {
		return nil, ErrInvalidProof
	}
	return raw, nil
}

// Authenticate verrouille d'abord le titulaire puis la session, y compris lors
// d'une fermeture globale. Le second verrou peut aussi attendre.
// Le temps de début de l'instruction SQL ne suffit donc pas à valider la preuve.
func Authenticate(ctx context.Context, tx pgx.Tx, hash []byte) (Session, error) {
	var s Session
	err := tx.QueryRow(ctx, `
		SELECT u.id::text FROM studysen.users u
		JOIN studysen.sessions s ON s.user_id = u.id
		WHERE s.access_hash = $1 AND u.suspended_at IS NULL
		FOR UPDATE OF u`, hash).Scan(&s.UserID)
	if err == nil {
		err = tx.QueryRow(ctx, `
			WITH locked AS MATERIALIZED (
				SELECT s.id, s.authenticated_at, s.access_expires_at, s.idle_expires_at, s.absolute_expires_at
				FROM studysen.sessions s JOIN studysen.users u ON u.id = s.user_id
				WHERE s.user_id = $1 AND s.access_hash = $2 AND s.revoked_at IS NULL
				  AND s.security_version = u.security_version AND u.email_verified_at <= statement_timestamp()
				FOR UPDATE OF s
			)
			SELECT id::text, authenticated_at > clock_timestamp() - interval '5 minutes'
			FROM locked WHERE authenticated_at <= clock_timestamp()
			  AND least(access_expires_at, idle_expires_at, absolute_expires_at) > clock_timestamp()`, s.UserID, hash).Scan(&s.sessionID, &s.recent)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, ErrInvalidProof
	}
	return s, err
}

// CloseAccount désactive le compte ou efface ses données dépendantes, avec
// le même verrou que la modification du profil et les décisions d'affiliation.
func (s Session) CloseAccount(ctx context.Context, tx pgx.Tx, erase bool, requestID string) error {
	if !s.recent {
		return ErrRecentProof
	}
	action := "account.deactivated"
	if erase {
		action = "account.deleted"
		if _, err := tx.Exec(ctx, "DELETE FROM studysen.users WHERE id = $1", s.UserID); err != nil {
			return err
		}
	} else {
		if _, err := tx.Exec(ctx, `UPDATE studysen.users SET suspended_at = clock_timestamp(),
			security_version = security_version + 1 WHERE id = $1`, s.UserID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE studysen.sessions SET revoked_at = clock_timestamp()
			WHERE user_id = $1 AND revoked_at IS NULL`, s.UserID); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, `INSERT INTO studysen.security_audit_events (actor_id, user_id, action, request_id)
		VALUES ($1, $1, $2, $3)`, s.UserID, action, requestID)
	return err
}
