// Package profiles gère les fiches étudiantes et leur audience.
package profiles

import (
	"cmp"
	"context"
	"errors"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"appen/vie-etu-api/internal/identity"
)

// Refus métier indépendants du transport HTTP.
var (
	ErrSessionRequired = errors.New("session de compte requise")
	ErrInvalid         = errors.New("valeur de profil invalide")
	ErrIncomplete      = errors.New("profil initial incomplet")
	ErrAffiliation     = errors.New("promotion inconnue sur ce campus")
	ErrTaken           = errors.New("pseudonyme réservé")
	ErrOnboarding      = errors.New("profil requis")
	ErrVerification    = errors.New("attestation requise")
	ErrNotFound        = errors.New("profil inaccessible")
)

var pseudonym = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
var uuid = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// Change distingue l'absence d'une propriété d'un effacement explicite.
type Change struct {
	Pseudonym, FirstName, LastName, Bio, Avatar *string
	Visible, ShowName, ShowPromotion            *bool
	CampusID, PromotionID                       *string
}

// Validate refuse les entrées ambiguës avant de réserver une connexion SQL.
func (c Change) Validate() error {
	if c.Pseudonym != nil && !pseudonym.MatchString(*c.Pseudonym) {
		return ErrInvalid
	}
	for _, name := range []*string{c.FirstName, c.LastName} {
		if name != nil && (*name == "" || strings.TrimSpace(*name) != *name ||
			utf8.RuneCountInString(*name) > 80 || strings.IndexFunc(*name, unicode.IsControl) >= 0) {
			return ErrInvalid
		}
	}
	if c.Bio != nil && (utf8.RuneCountInString(*c.Bio) > 500 || strings.ContainsRune(*c.Bio, 0)) {
		return ErrInvalid
	}
	if c.Avatar != nil {
		switch *c.Avatar {
		case "", "🌱", "🦊", "🐳", "🦉", "🌙", "🌻":
		default:
			return ErrInvalid
		}
	}
	if (c.CampusID == nil) != (c.PromotionID == nil) {
		return ErrInvalid
	}
	if c.CampusID != nil && (!uuid.MatchString(*c.CampusID) || !uuid.MatchString(*c.PromotionID)) {
		return ErrInvalid
	}
	return nil
}

// Profile est la vue privée du titulaire, y compris avant l'onboarding.
type Profile struct {
	ID                 string  `json:"id"`
	EmailVerified      bool    `json:"email_verified"`
	OnboardingRequired bool    `json:"onboarding_required"`
	Pseudonym          *string `json:"pseudonym"`
	FirstName          *string `json:"first_name"`
	LastName           *string `json:"last_name"`
	Avatar             string  `json:"avatar"`
	Bio                string  `json:"bio"`
	Visible            bool    `json:"visible"`
	ShowName           bool    `json:"show_name"`
	ShowPromotion      bool    `json:"show_promotion"`
	Declaration        *struct {
		RequestID   string `json:"request_id"`
		CampusID    string `json:"campus_id"`
		PromotionID string `json:"promotion_id"`
		Status      string `json:"status"`
	} `json:"declaration"`
	Affiliation *struct {
		CampusID    string `json:"campus_id"`
		PromotionID string `json:"promotion_id"`
		ValidUntil  string `json:"valid_until"`
	} `json:"affiliation"`
}

// Me sépare la dernière déclaration de l'attestation encore valide.
func Me(ctx context.Context, tx pgx.Tx, userID string) (Profile, error) {
	var p Profile
	err := tx.QueryRow(ctx, `
		SELECT u.id::text, u.email_verified_at <= statement_timestamp(),
			p.user_id IS NULL OR u.pseudonym IS NULL OR r.request_id IS NULL,
			u.pseudonym, p.first_name, p.last_name, coalesce(p.avatar,''), coalesce(p.bio,''),
			coalesce(p.visible,true), coalesce(p.show_name,false), coalesce(p.show_promotion,false),
			CASE WHEN r.request_id IS NOT NULL THEN jsonb_build_object(
				'request_id', r.request_id, 'campus_id', r.campus_id, 'promotion_id', r.promotion_id, 'status', r.status) END,
			CASE WHEN a.user_id IS NOT NULL THEN jsonb_build_object(
				'campus_id', a.campus_id, 'promotion_id', a.promotion_id,
				'valid_until', to_char(a.valid_until AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"')) END
		FROM studysen.users u LEFT JOIN studysen.profiles p ON p.user_id = u.id
		LEFT JOIN studysen.affiliation_requests r ON r.user_id = u.id
		LEFT JOIN studysen.active_affiliations a ON a.user_id = u.id
		WHERE u.id = $1`, userID).Scan(&p.ID, &p.EmailVerified, &p.OnboardingRequired,
		&p.Pseudonym, &p.FirstName, &p.LastName, &p.Avatar, &p.Bio, &p.Visible, &p.ShowName, &p.ShowPromotion,
		&p.Declaration, &p.Affiliation)
	return p, err
}

// Update modifie le compte déjà verrouillé. Une nouvelle déclaration reçoit
// toujours un nouvel identifiant, même lorsque le couple demandé est inchangé.
func Update(ctx context.Context, tx pgx.Tx, session identity.Session, requestID string, c Change) (Profile, error) {
	userID := session.UserID
	p, err := Me(ctx, tx, userID)
	if err != nil {
		return Profile{}, err
	}
	// Après l'inscription, seul le pseudo reste modifiable par continuation.
	// Toute nouvelle propriété de Change est ainsi refusée par défaut.
	if session.Continuation && !p.OnboardingRequired && c != (Change{Pseudonym: c.Pseudonym}) {
		return Profile{}, ErrSessionRequired
	}
	if p.OnboardingRequired && (c.Pseudonym == nil || c.FirstName == nil || c.LastName == nil || c.CampusID == nil) {
		return Profile{}, ErrIncomplete
	}
	if c.Pseudonym != nil {
		if _, err := tx.Exec(ctx, "UPDATE studysen.users SET pseudonym = $2 WHERE id = $1", userID, c.Pseudonym); err != nil {
			if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "23505" && pgErr.ConstraintName == "users_pseudonym_unique" {
				return Profile{}, ErrTaken
			}
			return Profile{}, err
		}
	}
	if c.CampusID != nil {
		if _, err := tx.Exec(ctx, "DELETE FROM studysen.affiliation_requests WHERE user_id = $1", userID); err != nil {
			return Profile{}, err
		}
		_, err := tx.Exec(ctx, `INSERT INTO studysen.affiliation_requests (user_id,campus_id,promotion_id)
			VALUES ($1,$2,$3)`, userID, c.CampusID, c.PromotionID)
		if err != nil {
			if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "23503" {
				return Profile{}, ErrAffiliation
			}
			return Profile{}, err
		}
	}
	_, err = tx.Exec(ctx, `INSERT INTO studysen.profiles
		(user_id, first_name, last_name, avatar, bio, visible, show_name, show_promotion)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
		ON CONFLICT (user_id) DO UPDATE SET first_name = excluded.first_name, last_name = excluded.last_name,
		avatar = excluded.avatar, bio = excluded.bio, visible = excluded.visible,
		show_name = excluded.show_name, show_promotion = excluded.show_promotion`,
		userID, cmp.Or(c.FirstName, p.FirstName), cmp.Or(c.LastName, p.LastName),
		cmp.Or(c.Avatar, &p.Avatar), cmp.Or(c.Bio, &p.Bio), cmp.Or(c.Visible, &p.Visible),
		cmp.Or(c.ShowName, &p.ShowName), cmp.Or(c.ShowPromotion, &p.ShowPromotion))
	if err != nil {
		return Profile{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO studysen.security_audit_events (actor_id,user_id,action,request_id)
		VALUES ($1,$1,'profile.updated',$2)`, userID, requestID)
	if err != nil {
		return Profile{}, err
	}
	return Me(ctx, tx, userID)
}

// ErrLimited indique que le titulaire a épuisé sa fenêtre d'une minute.
var ErrLimited = errors.New("limite de consultation ou de modification atteinte")

// TakeQuota borne les recherches et les essais de pseudonyme sur tous les
// appareils du titulaire. La fermeture du compte reste toujours accessible.
func TakeQuota(ctx context.Context, tx pgx.Tx, userID string) error {
	tag, err := tx.Exec(ctx, `
		INSERT INTO studysen.profile_quota AS q (user_id, started_at, attempts)
		VALUES ($1, statement_timestamp(), 1)
		ON CONFLICT (user_id) DO UPDATE SET
			started_at = CASE WHEN q.started_at <= excluded.started_at - interval '1 minute'
				THEN excluded.started_at ELSE q.started_at END,
			attempts = CASE WHEN q.started_at <= excluded.started_at - interval '1 minute'
				THEN 1 ELSE q.attempts + 1 END
		WHERE q.attempts < 60 OR q.started_at <= excluded.started_at - interval '1 minute'`, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrLimited
	}
	return nil
}
