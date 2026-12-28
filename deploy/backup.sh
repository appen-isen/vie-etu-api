#!/usr/bin/env bash
# Sauvegarde la base Studysen, en root, chaque nuit (studysen-backup.timer).
#
# 1. pg_dump au format custom dans un fichier partiel, jamais lisible par d'autres ;
# 2. relecture de l'archive par pg_restore --list : une archive tronquée ou
#    illisible n'est jamais conservée ;
# 3. rotation des copies locales ;
# 4. copie hors serveur chiffrée par restic si /etc/studysen/restic.env existe,
#    puis application de la politique de rétention.
set -Eeuo pipefail
umask 077

container=${STUDYSEN_DB_CONTAINER:-studysen-db}
dir=${STUDYSEN_BACKUP_DIR:-/var/lib/studysen/backups}
keep=${STUDYSEN_BACKUP_KEEP:-7}
restic_env=${STUDYSEN_RESTIC_ENV:-/etc/studysen/restic.env}
restic_image=docker.io/restic/restic:0.20.0@sha256:93999df80d4ac6cb148e82d2ef1fe6a81996f17ff535e772723538211b31555a

log() { printf '%s %s\n' "$(date -u +%FT%TZ)" "$*"; }

if [[ ! $keep =~ ^[1-9][0-9]{0,2}$ ]]; then
    echo "STUDYSEN_BACKUP_KEEP doit être un entier entre 1 et 999" >&2
    exit 2
fi
mkdir -p "$dir"
name="studysen-$(date -u +%Y%m%dT%H%M%SZ).dump"
partial="$dir/.$name.partial"
trap 'rm -f -- "$partial"' EXIT

log "export de la base"
podman exec -u postgres "$container" pg_dump -U postgres -d studysen --format=custom --no-password > "$partial"
podman exec -i "$container" pg_restore --list > /dev/null < "$partial"
mv -- "$partial" "$dir/$name"
log "archive vérifiée : $name ($(stat -c %s "$dir/$name") octets)"

# Les noms sont horodatés : l'ordre lexical est l'ordre chronologique.
mapfile -t dumps < <(find "$dir" -maxdepth 1 -name 'studysen-*.dump' -printf '%f\n' | sort -r)
for old in "${dumps[@]:keep}"; do
    rm -f -- "${dir:?}/$old"
    log "copie locale supprimée : $old"
done

if [[ ! -f $restic_env ]]; then
    log "aucune copie hors serveur configurée ($restic_env absent)"
    exit 0
fi
restic() {
    podman run --rm --env-file "$restic_env" --hostname studysen \
        -v "$dir:/backups:ro,Z" -v studysen-restic-cache:/root/.cache/restic \
        "$restic_image" "$@"
}
log "copie hors serveur chiffrée"
restic backup --tag studysen "/backups/$name"
restic forget --tag studysen --keep-daily 7 --keep-weekly 4 --keep-monthly 12 --prune
log "sauvegarde terminée"
