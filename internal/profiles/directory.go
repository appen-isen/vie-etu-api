package profiles

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Campus expose les promotions proposées pour une déclaration.
type Campus struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Promotions []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"promotions"`
}

// Campuses inclut les campus sans promotion pour distinguer ce cas d'une panne.
func Campuses(ctx context.Context, tx pgx.Tx) ([]Campus, error) {
	rows, err := tx.Query(ctx, `
		SELECT c.id::text, c.name,
			coalesce(jsonb_agg(jsonb_build_object('id',p.id,'name',p.name)
				ORDER BY p.name) FILTER (WHERE p.id IS NOT NULL), '[]'::jsonb)
		FROM studysen.campuses c LEFT JOIN studysen.promotions p ON p.campus_id = c.id
		GROUP BY c.id ORDER BY c.name`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Campus])
}

// Filter sélectionne un profil par UUID ou une page par préfixe de pseudo.
type Filter struct {
	ID, Prefix, Cursor string
	Limit              int
}

// Validate borne la page avant l'ajout de la ligne témoin.
func (f Filter) Validate() error {
	if f.Limit < 1 || f.Limit > 100 || (f.Prefix != "" && !pseudonym.MatchString(f.Prefix)) ||
		(f.Cursor != "" && !uuid.MatchString(f.Cursor)) || (f.ID != "" && !uuid.MatchString(f.ID)) {
		return ErrInvalid
	}
	return nil
}

type student struct {
	ID          string  `json:"id"`
	Pseudonym   string  `json:"pseudonym"`
	Avatar      string  `json:"avatar"`
	Bio         string  `json:"bio"`
	CampusID    string  `json:"campus_id"`
	FirstName   *string `json:"first_name,omitempty"`
	LastName    *string `json:"last_name,omitempty"`
	PromotionID *string `json:"promotion_id,omitempty"`
}

// Page ne contient que les données autorisées au moment de la lecture.
type Page struct {
	Items      []student `json:"items"`
	NextCursor string    `json:"next_cursor,omitempty"`
}

// Directory utilise exactement la même projection pour une liste et un détail.
// Le campus du lecteur est revérifié dans la requête qui divulgue les données.
func Directory(ctx context.Context, tx pgx.Tx, userID string, f Filter) (Page, error) {
	me, err := Me(ctx, tx, userID)
	if err != nil {
		return Page{}, err
	}
	if me.OnboardingRequired {
		return Page{}, ErrOnboarding
	}
	if me.Affiliation == nil {
		return Page{}, ErrVerification
	}
	rows, err := tx.Query(ctx, `
		SELECT u.id::text, u.pseudonym, p.avatar, p.bio, a.campus_id::text,
			CASE WHEN p.show_name THEN p.first_name END,
			CASE WHEN p.show_name THEN p.last_name END,
			CASE WHEN p.show_promotion THEN a.promotion_id::text END
		FROM studysen.active_affiliations viewer
		JOIN studysen.active_affiliations a ON a.campus_id = viewer.campus_id
		JOIN studysen.users u ON u.id = a.user_id
		JOIN studysen.profiles p ON p.user_id = u.id
		WHERE viewer.user_id = $1 AND u.suspended_at IS NULL AND p.visible
		  AND ($2::uuid IS NULL OR u.id = $2)
		  AND starts_with(u.pseudonym_key, $3)
		  AND ($4::uuid IS NULL OR u.id > $4)
		ORDER BY u.id LIMIT $5`, userID, optionalID(f.ID), strings.ToLower(f.Prefix), optionalID(f.Cursor), f.Limit+1)
	if err != nil {
		return Page{}, err
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[student])
	if err != nil {
		return Page{}, err
	}
	if f.ID != "" && len(items) == 0 {
		return Page{}, ErrNotFound
	}
	page := Page{Items: items}
	if len(items) > f.Limit {
		page.Items = items[:f.Limit]
		page.NextCursor = items[f.Limit-1].ID
	}
	return page, nil
}

func optionalID(id string) *string {
	if id == "" {
		return nil
	}
	return &id
}
