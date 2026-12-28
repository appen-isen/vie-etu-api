#!/usr/bin/env bash
# Déploie une image de la branche develop sur l'instance de développement
# partagée, en root. Installé en /usr/local/sbin/studysen-dev-deploy.
#
#   studysen-dev-deploy dev-0123456789ab                       à la main
#   studysen-dev-deploy --config-stdin dev-0123456789ab < cfg  par la pipeline
#
# La pipeline passe par la clé du compte studysen-dev-deploy, limitée à cette
# commande : l'étiquette arrive dans SSH_ORIGINAL_COMMAND, la configuration
# (TUNNEL_TOKEN seulement) sur l'entrée standard.
#
# Étapes : télécharger les deux images, installer les fichiers de déploiement
# de la même image (extraits de l'image de migration), attendre la base,
# migrer, ajouter les données fictives, redémarrer l'API, démarrer le
# collecteur et le tunnel, vérifier la santé. Instance de développement : pas
# de retour arrière automatique, un échec est signalé et laisse la main.
set -Eeuo pipefail
umask 077

read_config=0
if [[ ${1:-} == --config-stdin ]]; then
    read_config=1
    shift
fi
tag=${1:-${SSH_ORIGINAL_COMMAND:-}}
if (($# > 1)) || [[ ! $tag =~ ^dev-[0-9a-f]{12}$ ]]; then
    echo "étiquette invalide : attendu dev-<12 hexadécimaux>" >&2
    exit 2
fi
registry=${STUDYSEN_REGISTRY:-ghcr.io/appen-isen/vie-etu-api}
attempts=${STUDYSEN_HEALTH_ATTEMPTS:-30}
etc=${DESTDIR:-}/etc/studysen-dev

log() { printf '%s %s\n' "$(date -u +%FT%TZ)" "$*"; }

if ((read_config)); then
    config=$(head -c 8193)
    ((${#config} <= 8192)) || { echo "configuration trop volumineuse" >&2; exit 2; }
    while IFS= read -r line; do
        [[ -n $line ]] || continue
        # Ni la valeur ni la ligne ne sont affichées : le jeton est secret.
        [[ $line == TUNNEL_TOKEN=* ]] || { echo "configuration : clé non autorisée" >&2; exit 2; }
        value=${line#TUNNEL_TOKEN=}
        [[ ! $value =~ [[:cntrl:]] ]] || { echo "configuration : TUNNEL_TOKEN invalide" >&2; exit 2; }
        export TUNNEL_TOKEN=$value
    done <<< "$config"
fi

work=$(mktemp -d)
container=''
trap '[[ -z $container ]] || podman rm "$container" > /dev/null 2>&1; rm -rf -- "$work"' EXIT

log "téléchargement de $tag"
podman pull "$registry:$tag"
podman pull "$registry-migrate:$tag"

log "fichiers de $tag"
container=$(podman create "$registry-migrate:$tag")
podman cp "$container:/bundle/." "$work/bundle"
podman rm "$container" > /dev/null
container=''
bash "$work/bundle/deploy/dev/install.sh" --no-deploy < /dev/null
unset TUNNEL_TOKEN
changes=$(cat "$etc/.changes" 2> /dev/null || true)

log "démarrage de la base"
systemctl start studysen-dev-db.service
ready=0
for ((i = 1; i <= attempts * 2; i++)); do
    if podman healthcheck run studysen-dev-db > /dev/null 2>&1; then
        ready=1
        break
    fi
    sleep 2
done
((ready)) || { log "base indisponible (journalctl -u studysen-dev-db)"; exit 1; }

log "migration"
podman tag "$registry-migrate:$tag" localhost/studysen-dev-migrate:current
systemctl reset-failed studysen-dev-migrate.service 2> /dev/null || true
if ! systemctl restart studysen-dev-migrate.service; then
    log "migration échouée : l'API n'a pas été redémarrée (journalctl -u studysen-dev-migrate)"
    exit 1
fi

# Données fictives idempotentes : campus, promotion et clubs de démonstration.
podman exec -i -u postgres studysen-dev-db psql -Xq -v ON_ERROR_STOP=1 -d studysen \
    -c 'SET ROLE studysen_migrator' -f - < "$work/bundle/scripts/seed.sql"

log "redémarrage de l'API"
podman tag "$registry:$tag" localhost/studysen-dev-api:current
systemctl restart studysen-dev-api.service
if [[ $changes == *relais=1* ]]; then
    systemctl restart studysen-dev-mailpit.service
else
    systemctl start studysen-dev-mailpit.service
fi
if [[ $changes == *tunnel=1* ]]; then
    systemctl restart studysen-dev-cloudflared.service
else
    systemctl start studysen-dev-cloudflared.service
fi

# Le collecteur, sur le même réseau, contient wget : il sert de sonde.
for ((i = 1; i <= attempts; i++)); do
    if podman exec studysen-dev-mailpit wget -qO- http://studysen-dev-api:8080/health 2> /dev/null | grep -q '"status":"ok"'; then
        log "$tag en service"
        exit 0
    fi
    sleep 2
done
log "API de développement indisponible (journalctl -u studysen-dev-api)"
exit 1
