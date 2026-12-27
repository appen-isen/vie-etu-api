package identity

import (
	"context"
	"crypto/hmac"
	"encoding/base64"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"appen/vie-etu-api/internal/config"
)

// EmailProof exige une seule méthode et le secret de l'appareil initiateur.
type EmailProof struct {
	ID, ContextSecret string
	OTP, LinkToken    *string
	Confirmed         *bool
}

// Continuation est une autorisation temporaire pour le profil personnel.
type Continuation struct {
	UserID, Token string
	ExpiresAt     time.Time
}

var sixDigits = regexp.MustCompile(`^[0-9]{6}$`)

func (p EmailProof) validate() (string, []byte, error) {
	var id pgtype.UUID
	if err := id.Scan(p.ID); err != nil || !strings.EqualFold(id.String(), p.ID) {
		return "", nil, ErrEmailInput
	}
	binding, err := AccessHash(p.ContextSecret)
	if err != nil {
		return "", nil, ErrEmailInput
	}
	switch {
	case p.OTP != nil && p.LinkToken == nil && p.Confirmed == nil && sixDigits.MatchString(*p.OTP):
	case p.OTP == nil && p.LinkToken != nil && p.Confirmed != nil && *p.Confirmed:
		if _, err := decodeSecret(*p.LinkToken); err != nil {
			return "", nil, ErrEmailInput
		}
	default:
		return "", nil, ErrEmailInput
	}
	return id.String(), binding, nil
}

type challenge struct {
	contextHash, otpMAC, linkHash []byte
	otpValid, linkValid           bool
}

func loadChallenge(ctx context.Context, tx pgx.Tx, id string) (challenge, error) {
	var c challenge
	err := tx.QueryRow(ctx, `
		WITH locked AS MATERIALIZED (
			SELECT context_hash,otp_hmac,link_hash,otp_expires_at,link_expires_at
			FROM studysen.auth_challenges
			WHERE id=$1 AND purpose='email' AND invalidated_at IS NULL
				AND consumed_at IS NULL AND delivered_at IS NOT NULL AND failed_attempts<5 FOR UPDATE
		)
		SELECT context_hash,otp_hmac,link_hash,otp_expires_at>clock_timestamp(),link_expires_at>clock_timestamp()
		FROM locked`, id).Scan(&c.contextHash, &c.otpMAC, &c.linkHash, &c.otpValid, &c.linkValid)
	return c, err
}

func rejectEmail(ctx context.Context, tx pgx.Tx, id, requestID string) error {
	if err := emailAudit(ctx, tx, requestID, id, "email.rejected", nil); err != nil {
		return err
	}
	return ErrInvalidProof
}

// VerifyEmail sérialise les deux voies sur la même cible. Le transport doit
// valider la transaction même lors d'un refus comptabilisé.
func VerifyEmail(ctx context.Context, tx pgx.Tx, cfg *config.Email, ip, requestID string, p EmailProof) (Continuation, error) {
	var result Continuation
	id, binding, err := p.validate()
	if err != nil {
		return result, err
	}
	if err := pinKeys(ctx, tx, cfg); err != nil {
		return result, err
	}
	if err := takeAttempt(ctx, tx, "verify.ip", mac(cfg.EmailKey, "ip", ip), 120); err != nil {
		return result, err
	}
	hash := base64.RawURLEncoding.EncodeToString(binding)
	if err := takeAttempt(ctx, tx, "verify.context", mac(cfg.EmailKey, "context", hash), 30); err != nil {
		return result, err
	}
	var target []byte
	err = tx.QueryRow(ctx, `SELECT email_hmac FROM studysen.auth_challenges WHERE id=$1 AND purpose='email'`, id).Scan(&target)
	if errors.Is(err, pgx.ErrNoRows) {
		return result, ErrInvalidProof
	}
	if err != nil {
		return result, err
	}
	if err := lockTarget(ctx, tx, target); err != nil {
		return result, err
	}
	if err := takeAttempt(ctx, tx, "verify.email", target, 30); err != nil {
		return result, err
	}

	var suspended bool
	var version int64
	err = tx.QueryRow(ctx, `SELECT id::text,security_version,suspended_at IS NOT NULL
		FROM studysen.users WHERE email_hmac=$1 FOR UPDATE`, target).Scan(&result.UserID, &version, &suspended)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return result, err
	}
	c, err := loadChallenge(ctx, tx, id)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return result, err
	}
	if err != nil || suspended || !hmac.Equal(c.contextHash, binding) {
		return result, rejectEmail(ctx, tx, id, requestID)
	}
	method := "otp"
	if p.OTP != nil {
		if !c.otpValid {
			return result, rejectEmail(ctx, tx, id, requestID)
		}
		if !hmac.Equal(c.otpMAC, mac(cfg.OTPKey, id, *p.OTP)) {
			_, err = tx.Exec(ctx, `UPDATE studysen.auth_challenges SET failed_attempts=failed_attempts+1,
				invalidated_at=CASE WHEN failed_attempts=4 THEN clock_timestamp() END WHERE id=$1`, id)
			if err != nil {
				return result, err
			}
			return result, rejectEmail(ctx, tx, id, requestID)
		}
	} else {
		method = "link"
		digest, err := AccessHash(*p.LinkToken)
		if err != nil || !c.linkValid || !hmac.Equal(c.linkHash, digest) {
			return result, rejectEmail(ctx, tx, id, requestID)
		}
	}
	if _, err := tx.Exec(ctx, "UPDATE studysen.auth_challenges SET consumed_at=clock_timestamp() WHERE id=$1", id); err != nil {
		return result, err
	}
	if result.UserID == "" {
		err = tx.QueryRow(ctx, `INSERT INTO studysen.users(email_hmac,email_key_version,email_verified_at)
			VALUES ($1,1,clock_timestamp()) RETURNING id::text,security_version`, target).Scan(&result.UserID, &version)
		if err != nil {
			return result, err
		}
	}
	token, digest := randomSecret()
	err = tx.QueryRow(ctx, `INSERT INTO studysen.auth_challenges(purpose,context_hash,user_id,security_version,
			method,continuation_hash,issued_at,expires_at)
		SELECT 'continuation',$1,$2,$3,$4,$5,t,t+interval '5 minutes'
		FROM (SELECT clock_timestamp() t) proof RETURNING expires_at`, binding, result.UserID, version, method, digest).Scan(&result.ExpiresAt)
	if err != nil {
		return result, err
	}
	if err := emailAudit(ctx, tx, requestID, id, "email.verified", &result.UserID); err != nil {
		return result, err
	}
	result.Token = token
	return result, nil
}

// AuthenticateContinuation recontrôle le compte, la version et le contexte.
// Aucune opération exigeant une session récente n'accepte cette preuve.
func AuthenticateContinuation(ctx context.Context, tx pgx.Tx, hash, binding []byte) (Session, error) {
	s := Session{Continuation: true}
	err := tx.QueryRow(ctx, `SELECT u.id::text FROM studysen.users u
		JOIN studysen.auth_challenges c ON u.id=c.user_id
		WHERE c.continuation_hash=$1 AND u.suspended_at IS NULL FOR UPDATE OF u`, hash).Scan(&s.UserID)
	if err == nil {
		var stored []byte
		err = tx.QueryRow(ctx, `
			WITH locked AS MATERIALIZED (
				SELECT c.context_hash,c.expires_at FROM studysen.auth_challenges c
				JOIN studysen.users u ON c.user_id=u.id
				WHERE c.purpose='continuation' AND c.user_id=$1 AND c.continuation_hash=$2
					AND c.consumed_at IS NULL AND c.invalidated_at IS NULL
					AND c.security_version=u.security_version FOR UPDATE OF c
			)
			SELECT context_hash FROM locked WHERE expires_at>clock_timestamp()`, s.UserID, hash).Scan(&stored)
		if err == nil && !hmac.Equal(stored, binding) {
			return Session{}, ErrInvalidProof
		}
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, ErrInvalidProof
	}
	return s, err
}
