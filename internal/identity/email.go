package identity

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"appen/vie-etu-api/internal/config"
)

// ErrEmailInput ne distingue pas un domaine exclu d'une adresse mal formée.
var ErrEmailInput = errors.New("requête de connexion invalide")

// Limited indique le délai en secondes avant une nouvelle tentative.
type Limited struct{ Seconds int }

func (e *Limited) Error() string { return "limite de connexion atteinte" }

var localPart = regexp.MustCompile(`^[A-Za-z0-9_+-]+(\.[A-Za-z0-9_+-]+)*$`)

func normalizeEmail(raw string, domains []string) (string, error) {
	local, domain, ok := strings.Cut(raw, "@")
	if strings.IndexFunc(domain, func(r rune) bool { return r > 127 }) >= 0 {
		return "", ErrEmailInput
	}
	domain = strings.ToLower(domain)
	if !ok || len(raw) > 254 || len(local) > 64 || !localPart.MatchString(local) || !slices.Contains(domains, domain) {
		return "", ErrEmailInput
	}
	return local + "@" + domain, nil
}

func mac(key []byte, purpose, value string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(purpose + "\x00" + value))
	return h.Sum(nil)
}

func randomSecret() (string, []byte) {
	raw := make([]byte, 32)
	rand.Read(raw)
	sum := sha256.Sum256(raw)
	return base64.RawURLEncoding.EncodeToString(raw), sum[:]
}

func pinKeys(ctx context.Context, tx pgx.Tx, cfg *config.Email) error {
	fingerprint := mac(cfg.EmailKey, "config", string(cfg.OTPKey))
	if _, err := tx.Exec(ctx, `INSERT INTO studysen.auth_keyset(version,fingerprint) VALUES(1,$1)
		ON CONFLICT DO NOTHING`, fingerprint); err != nil {
		return err
	}
	var saved []byte
	if err := tx.QueryRow(ctx, "SELECT fingerprint FROM studysen.auth_keyset WHERE version=1").Scan(&saved); err != nil {
		return err
	}
	if !hmac.Equal(saved, fingerprint) {
		return errors.New("clés IAM incompatibles avec la base")
	}
	return nil
}

// La même cible sérialise demande, renvoi et confirmation, même en l'absence
// de toute ligne de compte ou lors d'un changement de fenêtre de quota.
func lockTarget(ctx context.Context, tx pgx.Tx, target []byte) error {
	var key int64
	if _, err := binary.Decode(target, binary.BigEndian, &key); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", key)
	return err
}

func takeAttempt(ctx context.Context, tx pgx.Tx, dimension string, subject []byte, limit int) error {
	var next int
	err := tx.QueryRow(ctx, `
		INSERT INTO studysen.auth_rate_limits AS q(dimension,subject,expires_at,attempts)
		VALUES ($1,$2,clock_timestamp()+interval '15 minutes',1)
		ON CONFLICT(dimension,subject) DO UPDATE SET
			attempts=CASE WHEN q.expires_at <= clock_timestamp() THEN 1 ELSE least(q.attempts+1,$3+1) END,
			expires_at=CASE WHEN q.expires_at <= clock_timestamp() THEN excluded.expires_at ELSE q.expires_at END
		RETURNING CASE WHEN attempts>$3 THEN greatest(1,ceil(extract(epoch FROM expires_at-clock_timestamp()))::int) ELSE 0 END`,
		dimension, subject, limit).Scan(&next)
	if err != nil {
		return err
	}
	if next > 0 {
		return &Limited{Seconds: next}
	}
	return nil
}

// Delivery ne sérialise que les métadonnées publiques de l'envoi.
type Delivery struct {
	ID                 string `json:"challenge_id"`
	OTPSeconds         int    `json:"otp_expires_in"`
	LinkSeconds        int    `json:"link_expires_in"`
	ResendSeconds      int    `json:"resend_after"`
	address, otp, link string
}

// RequestEmail prépare le message en mémoire. L'envoi attend le commit de la
// transaction et ne dépend jamais de l’existence d’un compte.
func RequestEmail(ctx context.Context, tx pgx.Tx, cfg *config.Email, ip, address, contextHash string) (Delivery, error) {
	var d Delivery
	address, err := normalizeEmail(address, cfg.Domains)
	if err != nil {
		return d, err
	}
	binding, err := decodeSecret(contextHash)
	if err != nil {
		return d, ErrEmailInput
	}
	if err := pinKeys(ctx, tx, cfg); err != nil {
		return d, err
	}
	if err := takeAttempt(ctx, tx, "send.ip", mac(cfg.EmailKey, "ip", ip), 60); err != nil {
		return d, err
	}
	if err := takeAttempt(ctx, tx, "send.context", mac(cfg.EmailKey, "context", contextHash), 5); err != nil {
		return d, err
	}
	target := mac(cfg.EmailKey, "email", address)
	if err := lockTarget(ctx, tx, target); err != nil {
		return d, err
	}
	// Attendre une éventuelle fermeture avant d’émettre une nouvelle preuve.
	// La réponse publique reste indépendante de la ligne verrouillée.
	if _, err := tx.Exec(ctx, "SELECT FROM studysen.users WHERE email_hmac=$1 FOR UPDATE", target); err != nil {
		return d, err
	}
	var wait int
	err = tx.QueryRow(ctx, `SELECT greatest(0,ceil(extract(epoch FROM
		max(issued_at)+make_interval(secs=>$2)-clock_timestamp()))::int)
		FROM studysen.auth_challenges WHERE purpose='email' AND email_hmac=$1`, target, cfg.ResendSeconds).Scan(&wait)
	if err != nil {
		return d, err
	}
	if wait > 0 {
		return d, &Limited{Seconds: wait}
	}
	if err := takeAttempt(ctx, tx, "send.email", target, 5); err != nil {
		return d, err
	}
	if _, err := tx.Exec(ctx, `UPDATE studysen.auth_challenges SET invalidated_at=clock_timestamp()
		WHERE purpose='email' AND email_hmac=$1 AND consumed_at IS NULL AND invalidated_at IS NULL`, target); err != nil {
		return d, err
	}
	if err := tx.QueryRow(ctx, "SELECT gen_random_uuid()::text").Scan(&d.ID); err != nil {
		return d, err
	}
	code, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return d, err
	}
	d.address = address
	d.otp = fmt.Sprintf("%06d", code.Int64())
	link, digest := randomSecret()
	d.link = link
	d.OTPSeconds, d.LinkSeconds, d.ResendSeconds = cfg.OTPSeconds, cfg.LinkSeconds, cfg.ResendSeconds
	_, err = tx.Exec(ctx, `INSERT INTO studysen.auth_challenges
		(id,purpose,context_hash,email_hmac,key_version,issued_at,expires_at,otp_hmac,otp_expires_at,link_hash,link_expires_at)
		SELECT $1,'email',$2,$3,1,t,t+greatest(otp,link),$4,t+otp,$5,t+link
		FROM (SELECT clock_timestamp() t,make_interval(secs=>$6) otp,make_interval(secs=>$7) link) times`,
		d.ID, binding, target, mac(cfg.OTPKey, d.ID, d.otp), digest, d.OTPSeconds, d.LinkSeconds)
	return d, err
}

func emailAudit(ctx context.Context, tx pgx.Tx, requestID, id, action string, userID *string) error {
	_, err := tx.Exec(ctx, `INSERT INTO studysen.security_audit_events(actor_id,user_id,action,request_id,challenge_id)
		VALUES ($1,$1,$2,$3,$4)`, userID, action, requestID, id)
	return err
}

// RecordDelivery ne touche qu'au défi envoyé. Un retour SMTP tardif ne peut
// jamais rouvrir ni fermer un défi plus récent pour la même destination.
func (d Delivery) RecordDelivery(ctx context.Context, tx pgx.Tx, requestID string, sent bool) error {
	_, err := tx.Exec(ctx, `UPDATE studysen.auth_challenges SET
		delivered_at=CASE WHEN $2 THEN clock_timestamp() END,
		invalidated_at=CASE WHEN NOT $2 THEN clock_timestamp() END
		WHERE id=$1 AND purpose='email' AND consumed_at IS NULL AND invalidated_at IS NULL AND delivered_at IS NULL`, d.ID, sent)
	if err != nil {
		return err
	}
	action := "email.failed"
	if sent {
		action = "email.sent"
	}
	return emailAudit(ctx, tx, requestID, d.ID, action, nil)
}
