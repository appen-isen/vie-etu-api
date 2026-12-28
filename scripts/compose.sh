#!/usr/bin/env bash
set -euo pipefail

# Compose donne priorité au shell sur --env-file. Conserver l’environnement
# du moteur rootless mais utiliser les mêmes paramètres PostgreSQL que Goose.
unset POSTGRES_PASSWORD MIGRATOR_PASSWORD API_PASSWORD POSTGRES_PORT MAILPIT_SMTP_PORT MAILPIT_HTTP_PORT
engine=${CONTAINER_ENGINE:-podman}
case "$engine" in podman|docker) ;; *) echo "Moteur non pris en charge" >&2; exit 1 ;; esac
exec "$engine" compose -f docker-compose.yml --env-file .env "$@"
