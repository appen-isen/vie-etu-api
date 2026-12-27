package social

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Target désigne le contenu signalé : une publication ou un commentaire.
type Target struct {
	PostID, CommentID string
}

// ReportInput est le signalement d'un lecteur, motif obligatoire.
type ReportInput struct {
	Target
	Reason string
}

// Validate exige exactement une cible et un motif borné.
func (in ReportInput) Validate() error {
	if (in.PostID == "") == (in.CommentID == "") || ValidateText(in.Reason, maxReason) != nil {
		return ErrInvalid
	}
	for _, id := range []string{in.PostID, in.CommentID} {
		if id != "" && !uuid.MatchString(id) {
			return ErrInvalid
		}
	}
	return nil
}

// Report signale un contenu accessible au lecteur, autre que le sien.
func Report(ctx context.Context, tx pgx.Tx, userID string, in ReportInput) (string, error) {
	if err := in.Validate(); err != nil {
		return "", err
	}
	r, err := readerOf(ctx, tx, userID)
	if err != nil {
		return "", err
	}
	var publisher string
	if in.CommentID != "" {
		if _, publisher, err = commentPost(ctx, tx, r, in.CommentID); err != nil {
			return "", err
		}
	} else {
		if _, err := get(ctx, tx, r, in.PostID); err != nil {
			return "", err
		}
		if err := tx.QueryRow(ctx, `SELECT posted_by::text FROM studysen.posts WHERE id = $1`, in.PostID).Scan(&publisher); err != nil {
			return "", err
		}
	}
	if publisher == userID {
		return "", ErrInvalid
	}
	if err := quota(ctx, tx, `SELECT count(*) FROM studysen.reports
		WHERE reporter_id = $1 AND created_at > clock_timestamp() - interval '1 hour'`, userID, reportsPerHour); err != nil {
		return "", err
	}
	var post, comment *string
	if in.PostID != "" {
		post = &in.PostID
	} else {
		comment = &in.CommentID
	}
	var id string
	err = tx.QueryRow(ctx, `INSERT INTO studysen.reports (reporter_id, post_id, comment_id, reason)
		VALUES ($1, $2, $3, $4) RETURNING id::text`, userID, post, comment, in.Reason).Scan(&id)
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "23505" {
		return "", ErrReported
	}
	return id, err
}

// inScope limite un modérateur ($1) aux publications de son périmètre :
// toute publication destinée à son campus ou issue de celui-ci, ou celles de
// sa promotion. Une publication intercampus relève de chaque campus visé.
const inScope = `EXISTS (SELECT FROM studysen.scoped_roles r WHERE r.user_id = $1 AND ` + active + ` AND (
	(r.role = 'campus_moderator' AND (p.campus_id = r.campus_id OR p.audience = 'all'
		OR (p.audience = 'campuses' AND EXISTS (SELECT FROM studysen.post_campuses pc
			WHERE pc.post_id = p.id AND pc.campus_id = r.campus_id))))
	OR (r.role = 'class_moderator' AND p.audience = 'promotion' AND p.promotion_id = r.promotion_id)))`

// Flag est un signalement vu par la modération, avec la trace interne du
// publieur. L'identité du signalant n'est pas communiquée.
type Flag struct {
	ID                 string  `json:"id"`
	TargetKind         string  `json:"target_kind"`
	TargetID           string  `json:"target_id"`
	PostID             string  `json:"post_id"`
	Excerpt            string  `json:"excerpt"`
	Reason             string  `json:"reason"`
	Status             string  `json:"status"`
	Note               string  `json:"note"`
	CreatedAt          string  `json:"created_at"`
	DecidedAt          *string `json:"decided_at"`
	PublisherID        string  `json:"publisher_id"`
	PublisherPseudonym string  `json:"publisher_pseudonym"`
}

var flagSelect = `SELECT rp.id::text, CASE WHEN rp.post_id IS NULL THEN 'comment' ELSE 'post' END,
		COALESCE(rp.post_id, rp.comment_id)::text, p.id::text, left(COALESCE(cm.body, p.body), 280),
		rp.reason, rp.status, rp.note, ` + stamp("rp.created_at") + `, ` + stamp("rp.decided_at") + `,
		COALESCE(cm.author_id, p.posted_by)::text, COALESCE(pub.pseudonym, '')
	FROM studysen.reports rp
	LEFT JOIN studysen.comments cm ON cm.id = rp.comment_id
	JOIN studysen.posts p ON p.id = COALESCE(rp.post_id, cm.post_id)
	LEFT JOIN studysen.users pub ON pub.id = COALESCE(cm.author_id, p.posted_by)
	WHERE ` + inScope

func collectFlags(rows pgx.Rows) ([]Flag, error) {
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Flag])
}

func requireModerator(ctx context.Context, tx pgx.Tx, userID string) error {
	var ok bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM studysen.scoped_roles r WHERE r.user_id = $1
		AND r.role IN ('campus_moderator', 'class_moderator') AND `+active+`)`, userID).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return ErrNotModerator
	}
	return nil
}

// Queue liste les signalements d'un état donné dans le périmètre du
// modérateur, les plus anciens d'abord.
func Queue(ctx context.Context, tx pgx.Tx, moderatorID, status string) ([]Flag, error) {
	if status != "open" && status != "dismissed" && status != "actioned" {
		return nil, ErrInvalid
	}
	if err := requireModerator(ctx, tx, moderatorID); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, flagSelect+` AND rp.status = $2 ORDER BY rp.created_at, rp.id LIMIT $3`,
		moderatorID, status, listLimit)
	if err != nil {
		return nil, err
	}
	return collectFlags(rows)
}

// Decision est l'issue d'un signalement : classement ou masquage motivé.
type Decision struct {
	Action, Note string
}

// Validate impose un motif au masquage, affiché à l'auteur.
func (d Decision) Validate() error {
	switch d.Action {
	case "dismiss":
		if strings.ContainsRune(d.Note, 0) || len([]rune(d.Note)) > maxReason {
			return ErrInvalid
		}
	case "hide":
		if ValidateText(d.Note, maxReason) != nil {
			return ErrInvalid
		}
	default:
		return ErrInvalid
	}
	return nil
}

// Decide traite un signalement ouvert. Masquer le contenu clôt aussi les
// autres signalements ouverts sur la même cible. Un modérateur ne décide
// jamais sur son propre contenu.
func Decide(ctx context.Context, tx pgx.Tx, moderatorID, id, requestID string, d Decision) (Flag, error) {
	if !uuid.MatchString(id) {
		return Flag{}, ErrInvalid
	}
	if err := d.Validate(); err != nil {
		return Flag{}, err
	}
	if err := requireModerator(ctx, tx, moderatorID); err != nil {
		return Flag{}, err
	}
	// Le verrou sérialise deux décisions concurrentes ; un modérateur ne
	// tranche pas non plus son propre signalement.
	var own bool
	err := tx.QueryRow(ctx, `SELECT reporter_id = $2 FROM studysen.reports WHERE id = $1 FOR UPDATE`, id, moderatorID).Scan(&own)
	if errors.Is(err, pgx.ErrNoRows) {
		return Flag{}, ErrNotFound
	}
	if err != nil {
		return Flag{}, err
	}
	if own {
		return Flag{}, ErrSelfReview
	}
	rows, err := tx.Query(ctx, flagSelect+` AND rp.id = $2`, moderatorID, id)
	if err != nil {
		return Flag{}, err
	}
	list, err := collectFlags(rows)
	if err != nil {
		return Flag{}, err
	}
	if len(list) == 0 {
		return Flag{}, ErrNotFound
	}
	f := list[0]
	if f.PublisherID == moderatorID {
		return Flag{}, ErrSelfReview
	}
	if f.Status != "open" {
		return Flag{}, ErrClosed
	}
	subject := f.PublisherID
	if d.Action == "dismiss" {
		if _, err := tx.Exec(ctx, `UPDATE studysen.reports SET status = 'dismissed', note = $2, decided_by = $3,
			decided_at = clock_timestamp() WHERE id = $1`, id, d.Note, moderatorID); err != nil {
			return Flag{}, err
		}
		if err := record(ctx, tx, moderatorID, "report.dismissed", id, &subject, d.Note, requestID); err != nil {
			return Flag{}, err
		}
	} else {
		table, column := "posts", "post_id"
		if f.TargetKind == "comment" {
			table, column = "comments", "comment_id"
		}
		if _, err := tx.Exec(ctx, `UPDATE studysen.`+table+` SET hidden_at = clock_timestamp(), hidden_by = $2,
			hidden_reason = $3 WHERE id = $1 AND hidden_at IS NULL`, f.TargetID, moderatorID, d.Note); err != nil {
			return Flag{}, err
		}
		if _, err := tx.Exec(ctx, `UPDATE studysen.reports SET status = 'actioned', note = $2, decided_by = $3,
			decided_at = clock_timestamp() WHERE `+column+` = $1 AND status = 'open' AND reporter_id <> $3`,
			f.TargetID, d.Note, moderatorID); err != nil {
			return Flag{}, err
		}
		if err := record(ctx, tx, moderatorID, f.TargetKind+".hidden", f.TargetID, &subject, d.Note, requestID); err != nil {
			return Flag{}, err
		}
	}
	rows, err = tx.Query(ctx, flagSelect+` AND rp.id = $2`, moderatorID, id)
	if err != nil {
		return Flag{}, err
	}
	list, err = collectFlags(rows)
	if err != nil {
		return Flag{}, err
	}
	return list[0], nil
}
