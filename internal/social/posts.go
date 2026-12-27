package social

import (
	"context"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"

	"appen/vie-etu-api/internal/clubs"
)

// Draft est la publication demandée. Le campus et la promotion d'origine
// sont déduits du serveur (attestation, club ou rôle), jamais du client.
type Draft struct {
	Body        string
	Author      string // self, club ou promotion
	ClubID      string
	PromotionID string
	Audience    string // campus, promotion, campuses ou all
	CampusIDs   []string
}

// Validate vérifie la cohérence entre auteur et audience :
//   - self : son campus ou sa promotion ;
//   - club : le campus du club, une liste de campus ou tous les campus ;
//   - promotion : annonce officielle limitée à la promotion.
func (d Draft) Validate() error {
	if ValidateText(d.Body, maxPost) != nil {
		return ErrInvalid
	}
	switch d.Author {
	case "self":
		if d.ClubID != "" || d.PromotionID != "" || (d.Audience != "campus" && d.Audience != "promotion") {
			return ErrInvalid
		}
	case "club":
		if !uuid.MatchString(d.ClubID) || d.PromotionID != "" ||
			(d.Audience != "campus" && d.Audience != "campuses" && d.Audience != "all") {
			return ErrInvalid
		}
	case "promotion":
		if !uuid.MatchString(d.PromotionID) || d.ClubID != "" || d.Audience != "promotion" {
			return ErrInvalid
		}
	default:
		return ErrInvalid
	}
	if (d.Audience == "campuses") != (len(d.CampusIDs) > 0) || len(d.CampusIDs) > maxCampuses {
		return ErrInvalid
	}
	for i, id := range d.CampusIDs {
		if !uuid.MatchString(id) || slices.Contains(d.CampusIDs[:i], id) {
			return ErrInvalid
		}
	}
	return nil
}

// Author est l'auteur affiché : l'étudiant, le club ou la promotion.
type Author struct {
	Kind   string `json:"kind"`
	ID     string `json:"id"`
	Name   string `json:"name"`
	Avatar string `json:"avatar"`
}

// Post est la vue d'une publication accessible au lecteur.
type Post struct {
	ID           string         `json:"id"`
	Author       Author         `json:"author"`
	Audience     string         `json:"audience"`
	CampusID     string         `json:"campus_id"`
	PromotionID  *string        `json:"promotion_id"`
	CampusIDs    []string       `json:"campus_ids"`
	Body         string         `json:"body"`
	CreatedAt    string         `json:"created_at"`
	EditedAt     *string        `json:"edited_at"`
	Hidden       bool           `json:"hidden"`
	CommentCount int            `json:"comment_count"`
	Reactions    map[string]int `json:"reactions"`
	MyReaction   *string        `json:"my_reaction"`
}

var postSelect = `
	SELECT p.id::text, p.author_kind,
		CASE p.author_kind WHEN 'student' THEN p.author_id::text WHEN 'club' THEN p.club_id::text ELSE p.promotion_id::text END,
		CASE p.author_kind WHEN 'student' THEN COALESCE(u.pseudonym, '') WHEN 'club' THEN c.name ELSE pm.name END,
		CASE p.author_kind WHEN 'student' THEN COALESCE(pr.avatar, '') WHEN 'club' THEN c.logo ELSE '' END,
		p.audience, p.campus_id::text, p.promotion_id::text,
		ARRAY(SELECT pc.campus_id::text FROM studysen.post_campuses pc WHERE pc.post_id = p.id ORDER BY pc.campus_id),
		p.body, ` + stamp("p.created_at") + `, ` + stamp("p.edited_at") + `, p.hidden_at IS NOT NULL,
		(SELECT count(*) FROM studysen.comments cm WHERE cm.post_id = p.id AND cm.deleted_at IS NULL AND cm.hidden_at IS NULL)::int,
		COALESCE((SELECT jsonb_object_agg(emoji, n) FROM (SELECT emoji, count(*) AS n FROM studysen.reactions r
			WHERE r.post_id = p.id GROUP BY emoji) agg), '{}'::jsonb),
		(SELECT r.emoji FROM studysen.reactions r WHERE r.post_id = p.id AND r.user_id = $1)
	FROM studysen.posts p
	LEFT JOIN studysen.users u ON u.id = p.author_id
	LEFT JOIN studysen.profiles pr ON pr.user_id = p.author_id
	LEFT JOIN studysen.clubs c ON c.id = p.club_id
	LEFT JOIN studysen.promotions pm ON pm.id = p.promotion_id
	WHERE ` + visible

func collectPosts(rows pgx.Rows) ([]Post, error) {
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Post, error) {
		var p Post
		err := row.Scan(&p.ID, &p.Author.Kind, &p.Author.ID, &p.Author.Name, &p.Author.Avatar, &p.Audience,
			&p.CampusID, &p.PromotionID, &p.CampusIDs, &p.Body, &p.CreatedAt, &p.EditedAt, &p.Hidden,
			&p.CommentCount, &p.Reactions, &p.MyReaction)
		return p, err
	})
}

// Get charge une publication si elle est accessible au lecteur : un lien
// direct hors audience est introuvable.
func Get(ctx context.Context, tx pgx.Tx, userID, id string) (Post, error) {
	if !uuid.MatchString(id) {
		return Post{}, ErrInvalid
	}
	r, err := readerOf(ctx, tx, userID)
	if err != nil {
		return Post{}, err
	}
	return get(ctx, tx, r, id)
}

func get(ctx context.Context, tx pgx.Tx, r reader, id string) (Post, error) {
	rows, err := tx.Query(ctx, postSelect+` AND p.id = $4`, r.id, r.campus, r.promotion, id)
	if err != nil {
		return Post{}, err
	}
	list, err := collectPosts(rows)
	if err != nil {
		return Post{}, err
	}
	if len(list) == 0 {
		return Post{}, ErrNotFound
	}
	return list[0], nil
}

// FeedQuery pagine le fil par curseur : before est l'identifiant de la
// dernière publication reçue.
type FeedQuery struct {
	Before, ClubID string
	Limit          int
}

// Feed retourne les publications accessibles au lecteur, récentes d'abord.
func Feed(ctx context.Context, tx pgx.Tx, userID string, q FeedQuery) ([]Post, error) {
	if q.Limit < 1 || q.Limit > 50 || (q.Before != "" && !uuid.MatchString(q.Before)) ||
		(q.ClubID != "" && !uuid.MatchString(q.ClubID)) {
		return nil, ErrInvalid
	}
	r, err := readerOf(ctx, tx, userID)
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, postSelect+`
		AND ($4 = '' OR (p.created_at, p.id) < (SELECT b.created_at, b.id FROM studysen.posts b WHERE b.id::text = $4))
		AND ($5 = '' OR p.club_id::text = $5)
		ORDER BY p.created_at DESC, p.id DESC LIMIT $6`, r.id, r.campus, r.promotion, q.Before, q.ClubID, q.Limit)
	if err != nil {
		return nil, err
	}
	return collectPosts(rows)
}

// delegateOf indique si le titulaire est délégué ou suppléant actif de la
// promotion, seuls habilités aux annonces officielles.
func delegateOf(ctx context.Context, tx pgx.Tx, userID, promotionID string) (string, bool, error) {
	var campus string
	err := tx.QueryRow(ctx, `SELECT r.campus_id::text FROM studysen.scoped_roles r
		WHERE r.user_id = $1 AND r.promotion_id = $2 AND r.role IN ('class_delegate', 'class_deputy') AND `+active+`
		LIMIT 1`, userID, promotionID).Scan(&campus)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	return campus, err == nil, err
}

// Create publie au nom de l'auteur demandé, après vérification de
// l'habilitation : publieur du club ou délégué de la promotion.
func Create(ctx context.Context, tx pgx.Tx, userID string, d Draft) (Post, error) {
	if err := d.Validate(); err != nil {
		return Post{}, err
	}
	r, err := readerOf(ctx, tx, userID)
	if err != nil {
		return Post{}, err
	}
	if err := quota(ctx, tx, `SELECT count(*) FROM studysen.posts
		WHERE posted_by = $1 AND created_at > clock_timestamp() - interval '1 hour'`, userID, postsPerHour); err != nil {
		return Post{}, err
	}
	var authorID, clubID, promotionID *string
	campus := r.campus
	switch d.Author {
	case "self":
		authorID = &userID
		if d.Audience == "promotion" {
			promotionID = &r.promotion
		}
	case "club":
		ok, err := clubs.Can(ctx, tx, d.ClubID, userID, clubs.PublishPosts)
		if err != nil {
			return Post{}, err
		}
		if !ok {
			return Post{}, ErrNotPublisher
		}
		if err := tx.QueryRow(ctx, `SELECT campus_id::text FROM studysen.clubs WHERE id = $1`, d.ClubID).Scan(&campus); err != nil {
			return Post{}, err
		}
		clubID = &d.ClubID
	case "promotion":
		delegateCampus, ok, err := delegateOf(ctx, tx, userID, d.PromotionID)
		if err != nil {
			return Post{}, err
		}
		if !ok {
			return Post{}, ErrNotPublisher
		}
		campus, promotionID = delegateCampus, &d.PromotionID
	}
	if len(d.CampusIDs) > 0 {
		var known int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM studysen.campuses WHERE id::text = ANY($1)`, d.CampusIDs).Scan(&known); err != nil {
			return Post{}, err
		}
		if known != len(d.CampusIDs) {
			return Post{}, ErrInvalid
		}
	}
	var id string
	if err := tx.QueryRow(ctx, `INSERT INTO studysen.posts
		(author_kind, author_id, club_id, campus_id, promotion_id, posted_by, audience, body)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id::text`,
		map[string]string{"self": "student", "club": "club", "promotion": "promotion"}[d.Author],
		authorID, clubID, campus, promotionID, userID, d.Audience, d.Body).Scan(&id); err != nil {
		return Post{}, err
	}
	for _, c := range d.CampusIDs {
		if _, err := tx.Exec(ctx, `INSERT INTO studysen.post_campuses (post_id, campus_id) VALUES ($1, $2)`, id, c); err != nil {
			return Post{}, err
		}
	}
	return get(ctx, tx, r, id)
}

// owned verrouille une publication que le titulaire peut modifier : la
// sienne, celle d'un club dont il est publieur, ou l'annonce de sa promotion.
func owned(ctx context.Context, tx pgx.Tx, userID, id string) (reader, bool, error) {
	if !uuid.MatchString(id) {
		return reader{}, false, ErrInvalid
	}
	r, err := readerOf(ctx, tx, userID)
	if err != nil {
		return r, false, err
	}
	var kind string
	var author, club, promotion *string
	var hidden bool
	err = tx.QueryRow(ctx, `SELECT author_kind, author_id::text, club_id::text, promotion_id::text, hidden_at IS NOT NULL
		FROM studysen.posts WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`, id).Scan(&kind, &author, &club, &promotion, &hidden)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, false, ErrNotFound
	}
	if err != nil {
		return r, false, err
	}
	var ok bool
	switch kind {
	case "student":
		ok = *author == userID
	case "club":
		ok, err = clubs.Can(ctx, tx, *club, userID, clubs.PublishPosts)
	default:
		_, ok, err = delegateOf(ctx, tx, userID, *promotion)
	}
	if err != nil {
		return r, false, err
	}
	if !ok {
		// Une publication qu'on ne gère pas reste introuvable si elle est
		// hors audience ; sinon le refus est explicite.
		if _, err := get(ctx, tx, r, id); err != nil {
			return r, false, err
		}
		return r, false, ErrNotPublisher
	}
	return r, hidden, nil
}

// Edit remplace le texte d'une publication. L'audience est immuable et une
// publication masquée par la modération ne peut plus être modifiée.
func Edit(ctx context.Context, tx pgx.Tx, userID, id, body string) (Post, error) {
	if err := ValidateText(body, maxPost); err != nil {
		return Post{}, err
	}
	r, hidden, err := owned(ctx, tx, userID, id)
	if err != nil {
		return Post{}, err
	}
	if hidden {
		return Post{}, ErrHidden
	}
	if _, err := tx.Exec(ctx, `UPDATE studysen.posts SET body = $2, edited_at = clock_timestamp() WHERE id = $1`, id, body); err != nil {
		return Post{}, err
	}
	return get(ctx, tx, r, id)
}

// Delete retire une publication sans effacer sa trace interne.
func Delete(ctx context.Context, tx pgx.Tx, userID, id, requestID string) error {
	if _, _, err := owned(ctx, tx, userID, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE studysen.posts SET deleted_at = clock_timestamp() WHERE id = $1`, id); err != nil {
		return err
	}
	return record(ctx, tx, userID, "post.deleted", id, nil, "", requestID)
}
