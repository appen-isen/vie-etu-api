package hours

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// Entry est une écriture du registre des crédits du titulaire.
type Entry struct {
	DeclarationID string `json:"declaration_id"`
	Kind          string `json:"kind"`
	Minutes       int    `json:"minutes"`
	Reason        string `json:"reason"`
	CreatedAt     string `json:"created_at"`
}

// Event est une étape de l'historique du titulaire, sans l'identité de
// l'acteur.
type Event struct {
	ResourceID string `json:"resource_id"`
	Action     string `json:"action"`
	Note       string `json:"note"`
	OccurredAt string `json:"occurred_at"`
}

// Dashboard réunit les heures acquises, celles en attente et l'historique.
// acquired_minutes est réconciliable avec la somme de ledger.
type Dashboard struct {
	AcquiredMinutes int           `json:"acquired_minutes"`
	PendingMinutes  int           `json:"pending_minutes"`
	Declarations    []Declaration `json:"declarations"`
	Ledger          []Entry       `json:"ledger"`
	History         []Event       `json:"history"`
}

// Summary construit le tableau de bord du titulaire. Les minutes en attente
// regroupent les déclarations soumises et prévalidées : aucune n'est acquise.
func Summary(ctx context.Context, tx pgx.Tx, userID string) (Dashboard, error) {
	var b Dashboard
	rows, err := tx.Query(ctx, declarationSelect+`
		WHERE d.user_id = $1 ORDER BY d.submitted_at DESC, d.id DESC`, userID)
	if err != nil {
		return b, err
	}
	queued, err := collect(rows)
	if err != nil {
		return b, err
	}
	b.Declarations = make([]Declaration, len(queued))
	for i, q := range queued {
		b.Declarations[i] = q.Declaration
		if q.Status == "submitted" || q.Status == "prevalidated" {
			b.PendingMinutes += q.Minutes
		}
	}
	rows, err = tx.Query(ctx, `
		SELECT declaration_id::text, kind, minutes, reason, `+stamp("created_at")+`
		FROM studysen.hour_ledger WHERE user_id = $1 ORDER BY created_at, id`, userID)
	if err != nil {
		return b, err
	}
	if b.Ledger, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Entry]); err != nil {
		return b, err
	}
	for _, e := range b.Ledger {
		b.AcquiredMinutes += e.Minutes
	}
	rows, err = tx.Query(ctx, `
		SELECT resource_id::text, action, note, `+stamp("occurred_at")+`
		FROM studysen.hour_events WHERE subject_id = $1 ORDER BY occurred_at, resource_id`, userID)
	if err != nil {
		return b, err
	}
	b.History, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Event])
	return b, err
}
