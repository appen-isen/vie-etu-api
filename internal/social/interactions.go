package social

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// open vérifie qu'une publication est accessible et ouverte aux interactions.
func open(ctx context.Context, tx pgx.Tx, r reader, postID string) error {
	if !uuid.MatchString(postID) {
		return ErrInvalid
	}
	p, err := get(ctx, tx, r, postID)
	if err != nil {
		return err
	}
	if p.Hidden {
		return ErrHidden
	}
	return nil
}

// Comment est un commentaire visible du lecteur. Un commentaire masqué
// n'est visible que de son auteur.
type Comment struct {
	ID        string `json:"id"`
	PostID    string `json:"post_id"`
	Author    Author `json:"author"`
	Body      string `json:"body"`
	CreatedAt string `json:"created_at"`
	Hidden    bool   `json:"hidden"`
}

var commentSelect = `SELECT cm.id::text, cm.post_id::text, 'student', u.id::text, COALESCE(u.pseudonym, ''),
		COALESCE(pr.avatar, ''), cm.body, ` + stamp("cm.created_at") + `, cm.hidden_at IS NOT NULL
	FROM studysen.comments cm
	JOIN studysen.users u ON u.id = cm.author_id
	LEFT JOIN studysen.profiles pr ON pr.user_id = u.id
	WHERE cm.deleted_at IS NULL AND (cm.hidden_at IS NULL OR cm.author_id = $1)`

func collectComments(rows pgx.Rows) ([]Comment, error) {
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Comment, error) {
		var c Comment
		err := row.Scan(&c.ID, &c.PostID, &c.Author.Kind, &c.Author.ID, &c.Author.Name, &c.Author.Avatar,
			&c.Body, &c.CreatedAt, &c.Hidden)
		return c, err
	})
}

// Comments liste les commentaires d'une publication accessible, dans
// l'ordre de la conversation.
func Comments(ctx context.Context, tx pgx.Tx, userID, postID string) ([]Comment, error) {
	if !uuid.MatchString(postID) {
		return nil, ErrInvalid
	}
	r, err := readerOf(ctx, tx, userID)
	if err != nil {
		return nil, err
	}
	if _, err := get(ctx, tx, r, postID); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, commentSelect+` AND cm.post_id = $2 ORDER BY cm.created_at, cm.id LIMIT $3`,
		userID, postID, listLimit)
	if err != nil {
		return nil, err
	}
	return collectComments(rows)
}

// AddComment commente une publication accessible et non masquée.
func AddComment(ctx context.Context, tx pgx.Tx, userID, postID, body string) (Comment, error) {
	if err := ValidateText(body, maxComment); err != nil {
		return Comment{}, err
	}
	r, err := readerOf(ctx, tx, userID)
	if err != nil {
		return Comment{}, err
	}
	if err := open(ctx, tx, r, postID); err != nil {
		return Comment{}, err
	}
	if err := quota(ctx, tx, `SELECT count(*) FROM studysen.comments
		WHERE author_id = $1 AND created_at > clock_timestamp() - interval '1 hour'`, userID, commentsPerHour); err != nil {
		return Comment{}, err
	}
	var id string
	if err := tx.QueryRow(ctx, `INSERT INTO studysen.comments (post_id, author_id, body) VALUES ($1, $2, $3) RETURNING id::text`,
		postID, userID, body).Scan(&id); err != nil {
		return Comment{}, err
	}
	rows, err := tx.Query(ctx, commentSelect+` AND cm.id = $2`, userID, id)
	if err != nil {
		return Comment{}, err
	}
	list, err := collectComments(rows)
	if err != nil {
		return Comment{}, err
	}
	return list[0], nil
}

// DeleteComment retire un commentaire de son auteur ; celui d'un tiers est
// introuvable.
func DeleteComment(ctx context.Context, tx pgx.Tx, userID, id string) error {
	if !uuid.MatchString(id) {
		return ErrInvalid
	}
	tag, err := tx.Exec(ctx, `UPDATE studysen.comments SET deleted_at = clock_timestamp()
		WHERE id = $1 AND author_id = $2 AND deleted_at IS NULL`, id, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

var emojis = map[string]bool{"👍": true, "❤️": true, "🎉": true, "😂": true, "😮": true}

// ValidateEmoji n'accepte que la liste fermée des réactions.
func ValidateEmoji(e string) error {
	if !emojis[e] {
		return ErrInvalid
	}
	return nil
}

// React enregistre ou remplace la réaction du titulaire : une seule par
// publication.
func React(ctx context.Context, tx pgx.Tx, userID, postID, emoji string) (Post, error) {
	if err := ValidateEmoji(emoji); err != nil {
		return Post{}, err
	}
	r, err := readerOf(ctx, tx, userID)
	if err != nil {
		return Post{}, err
	}
	if err := open(ctx, tx, r, postID); err != nil {
		return Post{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO studysen.reactions (post_id, user_id, emoji) VALUES ($1, $2, $3)
		ON CONFLICT (post_id, user_id) DO UPDATE SET emoji = excluded.emoji, created_at = clock_timestamp()`,
		postID, userID, emoji); err != nil {
		return Post{}, err
	}
	return get(ctx, tx, r, postID)
}

// Unreact retire la réaction du titulaire. Le retrait est idempotent sur
// une publication accessible.
func Unreact(ctx context.Context, tx pgx.Tx, userID, postID string) error {
	r, err := readerOf(ctx, tx, userID)
	if err != nil {
		return err
	}
	if !uuid.MatchString(postID) {
		return ErrInvalid
	}
	if _, err := get(ctx, tx, r, postID); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `DELETE FROM studysen.reactions WHERE post_id = $1 AND user_id = $2`, postID, userID)
	return err
}

// commentPost retrouve la publication d'un commentaire accessible.
func commentPost(ctx context.Context, tx pgx.Tx, r reader, commentID string) (string, string, error) {
	var postID, author string
	err := tx.QueryRow(ctx, `SELECT post_id::text, author_id::text FROM studysen.comments
		WHERE id = $1 AND deleted_at IS NULL AND (hidden_at IS NULL OR author_id = $2)`, commentID, r.id).Scan(&postID, &author)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", ErrNotFound
	}
	if err != nil {
		return "", "", err
	}
	if _, err := get(ctx, tx, r, postID); err != nil {
		return "", "", err
	}
	return postID, author, nil
}
