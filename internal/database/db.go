// Package database ouvre et vérifie le pool PostgreSQL.
package database

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgxpool"
)

// NewPool vérifie la connexion dans le délai de ctx. Les erreurs brutes
// d'analyse de pgx peuvent inclure des éléments de la chaîne de connexion.
func NewPool(ctx context.Context, databaseURL string) (*pgxpool.Pool, error) {
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, errors.New("configuration PostgreSQL invalide")
	}
	// Ce premier aller-retour refuse aussi une ancienne configuration locale
	// qui utiliserait le superutilisateur ou une base non migrée.
	const checkRole = `
		SELECT EXISTS (
			SELECT FROM pg_catalog.pg_roles r, pg_catalog.pg_namespace n
			WHERE r.rolname = current_user AND n.nspname = 'studysen'
			AND NOT (r.rolsuper OR r.rolcreatedb OR r.rolcreaterole OR r.rolreplication OR r.rolbypassrls)
			AND NOT has_database_privilege(current_database(), 'CREATE')
			AND has_schema_privilege(n.oid, 'USAGE')
			AND NOT has_schema_privilege(n.oid, 'CREATE')
			AND has_table_privilege(to_regclass('studysen.auth_challenges'), 'SELECT')
			AND has_table_privilege(to_regclass('studysen.profiles'), 'SELECT')
			AND has_table_privilege(to_regclass('studysen.active_affiliations'), 'SELECT')
			AND has_table_privilege(to_regclass('studysen.clubs'), 'SELECT')
			AND has_table_privilege(to_regclass('studysen.membership_requests'), 'SELECT')
			AND NOT has_table_privilege(to_regclass('studysen.student_identities'), 'INSERT,UPDATE,DELETE')
			AND has_table_privilege(to_regclass('studysen.hour_declarations'), 'SELECT')
			AND has_table_privilege(to_regclass('studysen.session_refresh_tokens'), 'SELECT')
			AND NOT has_table_privilege(to_regclass('studysen.sessions'), 'DELETE,TRUNCATE')
			AND NOT has_table_privilege(to_regclass('studysen.hour_ledger'), 'UPDATE,DELETE,TRUNCATE')
			AND NOT has_table_privilege(to_regclass('studysen.school_agents'), 'INSERT,UPDATE,DELETE')
			AND has_table_privilege(to_regclass('studysen.posts'), 'SELECT')
			AND NOT has_table_privilege(to_regclass('studysen.social_events'), 'UPDATE,DELETE,TRUNCATE')
		)`
	var allowed bool
	if err := pool.QueryRow(ctx, checkRole).Scan(&allowed); err != nil {
		pool.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("connexion PostgreSQL impossible")
	}
	if !allowed {
		pool.Close()
		return nil, errors.New("schéma ou privilèges PostgreSQL incompatibles avec l'API")
	}
	return pool, nil
}
