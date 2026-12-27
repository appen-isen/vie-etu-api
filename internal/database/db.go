// Package database gere la connexion a la base Postgres :
// ouverture du pool de connexions et verification au demarrage.
package database

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// NewPool ouvre un pool de connexions Postgres et verifie qu'il repond.
// Retourne une erreur si databaseURL est mal formee ou si la base
// ne repond pas avant la fin du contexte.
func NewPool(ctx context.Context, databaseURL string) (*pgxpool.Pool, error) {
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, fmt.Errorf("DATABASE_URL invalide: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("base de donnees injoignable: %w", err)
	}
	return pool, nil
}
