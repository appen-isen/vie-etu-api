package identity

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// ErrNotFound refuse une session absente ou appartenant à un tiers.
var ErrNotFound = errors.New("session introuvable")

// Durées des sessions mobiles, documentées dans la page « Sessions et
// connexion mobile » de la documentation des mainteneurs. Le jeton
// d'accès reste court ; l'application le renouvelle en arrière-plan, ce qui
// repousse l'inactivité sans jamais dépasser l'échéance maximale.
const (
	accessTTL   = 10 * time.Minute
	idleTTL     = 30 * 24 * time.Hour
	absoluteTTL = 90 * 24 * time.Hour
	listLimit   = 100
)

// TokenPair est la seule réponse qui transporte des secrets de session.
type TokenPair struct {
	SessionID         string    `json:"session_id"`
	AccessToken       string    `json:"access_token"`
	RefreshToken      string    `json:"refresh_token"`
	AccessExpiresAt   time.Time `json:"access_expires_at"`
	IdleExpiresAt     time.Time `json:"idle_expires_at"`
	AbsoluteExpiresAt time.Time `json:"absolute_expires_at"`
}

func (p *TokenPair) utc() {
	p.AccessExpiresAt = p.AccessExpiresAt.UTC()
	p.IdleExpiresAt = p.IdleExpiresAt.UTC()
	p.AbsoluteExpiresAt = p.AbsoluteExpiresAt.UTC()
}

func audit(ctx context.Context, tx pgx.Tx, userID, action, requestID string) error {
	_, err := tx.Exec(ctx, `INSERT INTO studysen.security_audit_events (actor_id, user_id, action, request_id)
		VALUES ($1, $1, $2, $3)`, userID, action, requestID)
	return err
}

// Finalize consomme la continuation verrouillée par AuthenticateContinuation
// et ouvre une session. L'instant d'authentification est celui de la preuve
// e-mail : la fraîcheur et l'échéance maximale en partent. L'appelant vérifie
// au préalable que le profil obligatoire est complété.
func (s Session) Finalize(ctx context.Context, tx pgx.Tx, continuationHash []byte, requestID string) (TokenPair, error) {
	var p TokenPair
	if !s.Continuation {
		return p, ErrInvalidProof
	}
	var method string
	var version int64
	var issued time.Time
	err := tx.QueryRow(ctx, `
		UPDATE studysen.auth_challenges SET consumed_at = clock_timestamp()
		WHERE purpose = 'continuation' AND continuation_hash = $1 AND user_id = $2
			AND consumed_at IS NULL AND invalidated_at IS NULL
		RETURNING method, security_version, issued_at`, continuationHash, s.UserID).Scan(&method, &version, &issued)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, ErrInvalidProof
	}
	if err != nil {
		return p, err
	}
	access, accessHash := randomSecret()
	refresh, refreshHash := randomSecret()
	err = tx.QueryRow(ctx, `
		INSERT INTO studysen.sessions (user_id, access_hash, security_version, method, authenticated_at,
			access_expires_at, idle_expires_at, absolute_expires_at, last_active_at)
		SELECT $1::uuid, $2::bytea, $3::bigint, $4::text, auth, least(now + $6::interval, auth + $8::interval),
			least(now + $7::interval, auth + $8::interval), auth + $8::interval, now
		FROM (SELECT clock_timestamp() AS now, $5::timestamptz AS auth) t
		RETURNING id::text, access_expires_at, idle_expires_at, absolute_expires_at`,
		s.UserID, accessHash, version, method, issued, accessTTL, idleTTL, absoluteTTL).
		Scan(&p.SessionID, &p.AccessExpiresAt, &p.IdleExpiresAt, &p.AbsoluteExpiresAt)
	if err != nil {
		return p, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO studysen.session_refresh_tokens (session_id, generation, token_hash)
		VALUES ($1, 1, $2)`, p.SessionID, refreshHash); err != nil {
		return p, err
	}
	if err := audit(ctx, tx, s.UserID, "session.created", requestID); err != nil {
		return p, err
	}
	p.AccessToken, p.RefreshToken = access, refresh
	p.utc()
	return p, nil
}

// Refresh fait tourner les deux secrets sous verrou, dans l'ordre compte puis
// session puis génération, comme Authenticate. Présenter une génération déjà
// consommée révoque toute la famille : l'appelant doit valider la transaction
// même lorsque ErrInvalidProof est retournée. Un renouvellement ne prolonge
// ni l'échéance maximale ni la fraîcheur de l'authentification.
// hash est l'empreinte du jeton présenté, calculée par AccessHash avant la
// transaction.
func Refresh(ctx context.Context, tx pgx.Tx, hash []byte, requestID string) (TokenPair, error) {
	var p TokenPair
	var userID string
	err := tx.QueryRow(ctx, `SELECT s.user_id::text FROM studysen.session_refresh_tokens r
		JOIN studysen.sessions s ON s.id = r.session_id WHERE r.token_hash = $1`, hash).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, ErrInvalidProof
	}
	if err != nil {
		return p, err
	}
	var userVersion int64
	var active bool
	if err := tx.QueryRow(ctx, `SELECT security_version, suspended_at IS NULL FROM studysen.users
		WHERE id = $1 FOR UPDATE`, userID).Scan(&userVersion, &active); err != nil {
		return p, err
	}
	var sessionVersion int64
	var revoked, valid bool
	if err := tx.QueryRow(ctx, `
		SELECT s.id::text, s.security_version, s.revoked_at IS NOT NULL,
			least(s.idle_expires_at, s.absolute_expires_at) > clock_timestamp()
		FROM studysen.sessions s JOIN studysen.session_refresh_tokens r ON r.session_id = s.id
		WHERE r.token_hash = $1 FOR UPDATE OF s`, hash).Scan(&p.SessionID, &sessionVersion, &revoked, &valid); err != nil {
		return p, err
	}
	var generation int
	var consumed bool
	if err := tx.QueryRow(ctx, `SELECT generation, consumed_at IS NOT NULL FROM studysen.session_refresh_tokens
		WHERE token_hash = $1 FOR UPDATE`, hash).Scan(&generation, &consumed); err != nil {
		return p, err
	}
	if consumed {
		if !revoked {
			if _, err := tx.Exec(ctx, `UPDATE studysen.sessions SET revoked_at = clock_timestamp(),
				revocation_reason = 'refresh_reuse' WHERE id = $1`, p.SessionID); err != nil {
				return p, err
			}
			if err := audit(ctx, tx, userID, "session.reuse_detected", requestID); err != nil {
				return p, err
			}
		}
		return TokenPair{}, ErrInvalidProof
	}
	if revoked || !valid || !active || sessionVersion != userVersion {
		return TokenPair{}, ErrInvalidProof
	}
	access, accessHash := randomSecret()
	refresh, refreshHash := randomSecret()
	if _, err := tx.Exec(ctx, `UPDATE studysen.session_refresh_tokens SET consumed_at = clock_timestamp()
		WHERE token_hash = $1`, hash); err != nil {
		return p, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO studysen.session_refresh_tokens (session_id, generation, token_hash)
		VALUES ($1, $2, $3)`, p.SessionID, generation+1, refreshHash); err != nil {
		return p, err
	}
	err = tx.QueryRow(ctx, `
		UPDATE studysen.sessions SET access_hash = $2,
			access_expires_at = least(clock_timestamp() + $3::interval, absolute_expires_at),
			idle_expires_at = least(clock_timestamp() + $4::interval, absolute_expires_at),
			last_active_at = clock_timestamp()
		WHERE id = $1 RETURNING access_expires_at, idle_expires_at, absolute_expires_at`,
		p.SessionID, accessHash, accessTTL, idleTTL).Scan(&p.AccessExpiresAt, &p.IdleExpiresAt, &p.AbsoluteExpiresAt)
	if err != nil {
		return p, err
	}
	p.AccessToken, p.RefreshToken = access, refresh
	p.utc()
	return p, nil
}

// Summary décrit une session active sans aucun secret ni empreinte.
type Summary struct {
	ID                string    `json:"id"`
	Current           bool      `json:"current"`
	LastActiveAt      time.Time `json:"last_active_at"`
	AbsoluteExpiresAt time.Time `json:"absolute_expires_at"`
}

// Sessions liste les sessions encore utilisables du titulaire.
func (s Session) Sessions(ctx context.Context, tx pgx.Tx) ([]Summary, error) {
	rows, err := tx.Query(ctx, `
		SELECT s.id::text, s.id::text = $2, COALESCE(s.last_active_at, s.authenticated_at), s.absolute_expires_at
		FROM studysen.sessions s JOIN studysen.users u ON u.id = s.user_id
		WHERE s.user_id = $1 AND s.revoked_at IS NULL AND s.security_version = u.security_version
			AND least(s.idle_expires_at, s.absolute_expires_at) > clock_timestamp()
		ORDER BY 3 DESC, 1 LIMIT $3`, s.UserID, s.sessionID, listLimit)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Summary])
	for i := range list {
		list[i].LastActiveAt = list[i].LastActiveAt.UTC()
		list[i].AbsoluteExpiresAt = list[i].AbsoluteExpiresAt.UTC()
	}
	return list, err
}

// Revoke ferme une session du titulaire, y compris la courante. Le retrait
// est idempotent ; la session d'un tiers est introuvable.
func (s Session) Revoke(ctx context.Context, tx pgx.Tx, id, requestID string) error {
	tag, err := tx.Exec(ctx, `UPDATE studysen.sessions SET revoked_at = clock_timestamp(), revocation_reason = 'logout'
		WHERE id = $1 AND user_id = $2 AND revoked_at IS NULL`, id, s.UserID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 1 {
		return audit(ctx, tx, s.UserID, "session.revoked", requestID)
	}
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM studysen.sessions WHERE id = $1 AND user_id = $2)`,
		id, s.UserID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return ErrNotFound
	}
	return nil
}

// RequireRecent exige une authentification de moins de cinq minutes pour
// une opération sensible.
func (s Session) RequireRecent() error {
	if !s.recent {
		return ErrRecentProof
	}
	return nil
}

// RevokeAll ferme toutes les sessions et invalide les continuations en
// cours : la nouvelle version de sécurité déclenche revoke_email_on_change.
func (s Session) RevokeAll(ctx context.Context, tx pgx.Tx, requestID string) error {
	if err := s.RequireRecent(); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE studysen.users SET security_version = security_version + 1 WHERE id = $1`,
		s.UserID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE studysen.sessions SET revoked_at = clock_timestamp(), revocation_reason = 'logout_all'
		WHERE user_id = $1 AND revoked_at IS NULL`, s.UserID); err != nil {
		return err
	}
	return audit(ctx, tx, s.UserID, "session.revoked_all", requestID)
}
