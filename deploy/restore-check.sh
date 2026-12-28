#!/usr/bin/env bash
# Restaure la dernière sauvegarde dans une base jetable, isolée du réseau, et
# vérifie son contenu. Exécuté chaque semaine (studysen-restore-check.timer) :
# une sauvegarde n'existe que si sa restauration a été prouvée.
#
#   studysen-restore-check [archive.dump]
set -Eeuo pipefail
umask 077

dir=${STUDYSEN_BACKUP_DIR:-/var/lib/studysen/backups}
database_psql=${STUDYSEN_DATABASE_PSQL:-/etc/studysen/initdb/database.psql}
image=docker.io/library/postgres:16-alpine@sha256:e7642ac3e515e24afb33f63eb6a21f3326e4c0ae6110129f5ef206ee48502c93

log() { printf '%s %s\n' "$(date -u +%FT%TZ)" "$*"; }

dump=${1:-}
if [[ -z $dump ]]; then
    dump=$(find "$dir" -maxdepth 1 -name 'studysen-*.dump' -printf '%p\n' | sort -r | head -n 1)
fi
if [[ -z $dump || ! -f $dump ]]; then
    echo "aucune sauvegarde à vérifier" >&2
    exit 1
fi

name="studysen-restore-check-$$"
podman run -d --rm --name "$name" --network none \
    -e POSTGRES_PASSWORD="$(head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \n')" -e POSTGRES_DB=studysen \
    "$image" > /dev/null
trap 'podman stop -t 5 "$name" > /dev/null 2>&1 || true' EXIT

# Le serveur d'initialisation n'écoute que sur le socket ; le serveur final
# écoute aussi en TCP local.
for _ in {1..60}; do
    podman exec "$name" pg_isready -q -h 127.0.0.1 -U postgres -d studysen && break
    sleep 1
done
sql() { podman exec -i "$name" psql -X -q -v ON_ERROR_STOP=1 -U postgres -d studysen "$@"; }

log "restauration de $(basename "$dump")"
sql -c 'CREATE ROLE studysen_migrator NOLOGIN; CREATE ROLE studysen_api NOLOGIN;'
sql < "$database_psql"
podman exec -i "$name" pg_restore -U postgres -d studysen --single-transaction --exit-on-error < "$dump"

checks=$(sql -At -c "SELECT
    (SELECT count(*) FROM public.goose_db_version WHERE is_applied AND version_id > 0),
    to_regclass('studysen.users') IS NOT NULL AND to_regclass('studysen.hour_ledger') IS NOT NULL,
    (SELECT count(*) FROM studysen.users)")
IFS='|' read -r migrations schema users <<< "$checks"
if [[ ! $migrations -gt 0 || $schema != t ]]; then
    echo "restauration incomplète : migrations=$migrations schéma=$schema" >&2
    exit 1
fi
log "restauration vérifiée : $migrations migrations, $users comptes"
