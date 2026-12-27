// Package social porte le réseau social étudiant : publications attribuées à
// leur véritable auteur, audience vérifiée, interactions et modération. Les
// droits sont évalués dans chaque requête : rien n'est lu depuis le client.
package social

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"appen/vie-etu-api/internal/profiles"
)

// Refus métier indépendants du transport HTTP.
var (
	ErrInvalid      = errors.New("contenu invalide")
	ErrNotFound     = errors.New("contenu introuvable ou hors audience")
	ErrNotPublisher = errors.New("habilitation de publication requise")
	ErrNotModerator = errors.New("rôle de modération requis")
	ErrSelfReview   = errors.New("modération de son propre contenu interdite")
	ErrHidden       = errors.New("contenu masqué par la modération")
	ErrClosed       = errors.New("signalement déjà traité")
	ErrReported     = errors.New("signalement déjà ouvert")
	ErrRoleExists   = errors.New("rôle déjà attribué")
	ErrLimited      = errors.New("trop de contributions récentes")
)

var uuid = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// Bornes anti-abus par compte sur une heure glissante : hypothèses du pilote.
const (
	postsPerHour    = 20
	commentsPerHour = 60
	reportsPerHour  = 20
	maxPost         = 2000
	maxComment      = 1000
	maxReason       = 500
	maxCampuses     = 20
	listLimit       = 200
)

func stamp(column string) string {
	return "to_char(" + column + ` AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"')`
}

// ValidateText exige un texte non vide, borné et sans caractère nul.
func ValidateText(s string, limit int) error {
	if strings.TrimSpace(s) == "" || utf8.RuneCountInString(s) > limit || strings.ContainsRune(s, 0) {
		return ErrInvalid
	}
	return nil
}

// reader est le lecteur attesté : son campus et sa promotion bornent ce
// qu'il voit. Un compte sans attestation n'a pas accès au réseau social.
type reader struct {
	id, campus, promotion string
}

func readerOf(ctx context.Context, tx pgx.Tx, userID string) (reader, error) {
	me, err := profiles.Me(ctx, tx, userID)
	if err != nil {
		return reader{}, err
	}
	if me.OnboardingRequired {
		return reader{}, profiles.ErrOnboarding
	}
	if me.Affiliation == nil {
		return reader{}, profiles.ErrVerification
	}
	return reader{userID, me.Affiliation.CampusID, me.Affiliation.PromotionID}, nil
}

// quota refuse une contribution au-delà du budget horaire du compte.
func quota(ctx context.Context, tx pgx.Tx, query, userID string, limit int) error {
	var n int
	if err := tx.QueryRow(ctx, query, userID).Scan(&n); err != nil {
		return err
	}
	if n >= limit {
		return ErrLimited
	}
	return nil
}

func record(ctx context.Context, tx pgx.Tx, actor, action, resource string, subject *string, note, requestID string) error {
	_, err := tx.Exec(ctx, `INSERT INTO studysen.social_events (actor_id, action, resource_id, subject_id, note, request_id)
		VALUES ($1, $2, $3, $4, $5, $6)`, actor, action, resource, subject, note, requestID)
	return err
}

// visible est la règle d'audience commune au fil, aux liens directs, aux
// commentaires, aux réactions et aux signalements. $1 lecteur, $2 campus,
// $3 promotion. Le publieur voit toujours sa publication, même masquée.
const visible = `p.deleted_at IS NULL AND (p.club_id IS NULL OR EXISTS (SELECT FROM studysen.clubs vc
		WHERE vc.id = p.club_id AND vc.deactivated_at IS NULL))
	AND (p.posted_by = $1 OR (p.hidden_at IS NULL AND (
		(p.audience = 'campus' AND p.campus_id = $2)
		OR (p.audience = 'promotion' AND p.promotion_id = $3)
		OR (p.audience = 'campuses' AND EXISTS (SELECT FROM studysen.post_campuses pc
			WHERE pc.post_id = p.id AND pc.campus_id = $2))
		OR p.audience = 'all')))`
