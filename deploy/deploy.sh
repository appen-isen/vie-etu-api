#!/usr/bin/env bash
# Déploie une version publiée de Studysen sur le serveur, en root.
#
#   studysen-deploy v1.2.3                              à la main
#   studysen-deploy --config-stdin v1.2.3 < configuration  par la pipeline
#
# La pipeline passe par une clé SSH limitée à cette commande (voir
# install.sh --ci-key) : --config-stdin est fixé dans authorized_keys et la
# version arrive dans SSH_ORIGINAL_COMMAND, seule valeur choisie à distance.
# La configuration tenue dans l'environnement GitHub « production » arrive sur
# l'entrée standard, au format CLÉ=valeur : seules les clés ci-dessous sont
# acceptées, puis validées par install.sh. Les mots de passe de la base et les clés IAM ne transitent
# jamais : ils sont générés sur le serveur au premier déploiement.
#
# Étapes : télécharger les deux images ; avec une configuration, installer les
# fichiers de déploiement de la même version, extraits de l'image de
# migration, puis continuer avec le script de cette version ; attendre la
# base ; migrer ; (re)démarrer l'API puis Caddy ; vérifier la santé. Si la
# migration échoue, rien n'est redémarré. Si l'API ne répond pas, l'image et
# la configuration précédentes sont remises en service. Les migrations sont
# additives : elles ne sont jamais annulées.
set -Eeuo pipefail
umask 077

read_config=0 activate=0
case ${1:-} in
    --config-stdin) read_config=1; shift ;;
    # Usage interne : suite d'un déploiement par le script de la version
    # déployée (voir plus bas). Jamais accessible par la clé de la pipeline,
    # dont la commande imposée commence par --config-stdin.
    --activate) activate=1; shift ;;
esac
version=${1:-${SSH_ORIGINAL_COMMAND:-}}
if (($# > 1)) || [[ ! $version =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
    echo "version invalide : attendu vX.Y.Z" >&2
    exit 2
fi
registry=${STUDYSEN_REGISTRY:-ghcr.io/appen-isen/vie-etu-api}
attempts=${STUDYSEN_HEALTH_ATTEMPTS:-30}
etc=${DESTDIR:-}/etc/studysen
units=${DESTDIR:-}/etc/containers/systemd

log() { printf '%s %s\n' "$(date -u +%FT%TZ)" "$*"; }

# --- Configuration transmise par la pipeline -------------------------------
keys=" STUDYSEN_MODE STUDYSEN_DOMAIN ACME_EMAIL IAM_DOMAINS IAM_LINK_ORIGIN IAM_SMTP_FROM IAM_SMTP_HOST IAM_SMTP_USER IAM_SMTP_PASSWORD TUNNEL_TOKEN "
config=''
if ((read_config)); then
    config=$(head -c 65537)
    if ((${#config} > 65536)); then
        echo "configuration trop volumineuse" >&2
        exit 2
    fi
fi
mode=''
if [[ -n $config ]]; then
    while IFS= read -r line; do
        [[ -n $line ]] || continue
        key=${line%%=*}
        # Ni la valeur ni la ligne ne sont jamais affichées : elles peuvent être secrètes.
        if [[ $line != *=* || $keys != *" $key "* ]]; then
            echo "configuration : clé non autorisée" >&2
            exit 2
        fi
        value=${line#*=}
        if [[ $value =~ [[:cntrl:]] ]]; then
            echo "configuration : $key invalide" >&2
            exit 2
        fi
        export "$key=$value"
    done <<< "$config"
    mode=${STUDYSEN_MODE:-caddy}
    unset STUDYSEN_MODE
    if [[ $mode != caddy && $mode != tunnel ]]; then
        echo "configuration : STUDYSEN_MODE vaut caddy ou tunnel" >&2
        exit 2
    fi
fi

# promote garde l'image en service sous le tag previous, puis active la nouvelle.
promote() {
    local local_name=$1 source=$2
    if podman image exists "$local_name:current"; then
        podman tag "$local_name:current" "$local_name:previous"
    fi
    podman tag "$source" "$local_name:current"
}

restore() {
    local local_name=$1
    if podman image exists "$local_name:previous"; then
        podman tag "$local_name:previous" "$local_name:current"
    fi
}

healthy() {
    local i
    for ((i = 1; i <= attempts; i++)); do
        # L'API n'est pas publiée : Caddy la joint sur le réseau privé.
        if podman exec studysen-caddy wget -qO- http://studysen-api:8080/health 2>/dev/null | grep -q '"status":"ok"'; then
            return 0
        fi
        sleep 2
    done
    return 1
}

# database_ready attend que PostgreSQL ait fini de démarrer, y compris sa
# première initialisation (création des rôles), avant toute migration.
database_ready() {
    local i
    for ((i = 1; i <= attempts * 2; i++)); do
        podman healthcheck run studysen-db > /dev/null 2>&1 && return 0
        sleep 2
    done
    return 1
}

# edge_state résume ce qui impose de redémarrer Caddy et le tunnel.
edge_state() {
    local file
    for file in "$units"/studysen-caddy.container "$units"/studysen-cloudflared.container \
        "$etc"/Caddyfile "$etc"/Caddyfile.tunnel "$etc"/caddy.env "$etc"/cloudflared.env; do
        if [[ -f $file ]]; then sha256sum "$file"; else echo "absent $file"; fi
    done | sha256sum
}

container=''
if ((activate)); then
    work=${STUDYSEN_WORK:-}
    edge_changed=${STUDYSEN_EDGE_CHANGED:-}
    if [[ ! -d $work/bundle || ! $edge_changed =~ ^[01]$ ]]; then
        echo "--activate : usage interne de studysen-deploy" >&2
        exit 2
    fi
else
    work=$(mktemp -d)
fi
trap '[[ -z $container ]] || podman rm "$container" > /dev/null 2>&1; rm -rf -- "$work"' EXIT

if ((!activate)); then
    # La pipeline relit cette ligne pour revenir à cette version si l'API
    # publique ne répond pas après le déploiement.
    running=$(podman image inspect localhost/studysen-api:current \
        --format '{{index .Config.Labels "org.opencontainers.image.version"}}' 2> /dev/null || true)
    if [[ $running =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
        log "version en service avant le déploiement : $running"
    fi

    log "téléchargement de $version"
    podman pull "$registry:$version"
    podman pull "$registry-migrate:$version"

    edge_before=$(edge_state)
    if [[ -n $config ]]; then
        # Les fichiers de déploiement voyagent dans l'image de migration, publiée
        # et attestée par la pipeline : ils correspondent exactement à la version.
        log "configuration et fichiers de $version"
        container=$(podman create "$registry-migrate:$version")
        podman cp "$container:/bundle/." "$work/bundle"
        podman rm "$container" > /dev/null
        container=''
        install -d -m 0700 "$work/env"
        if compgen -G "$etc/*.env" > /dev/null; then
            cp -p -- "$etc"/*.env "$work/env/"
        fi
        flags=(--no-deploy)
        [[ $mode == tunnel ]] && flags+=(--tunnel)
        bash "$work/bundle/deploy/install.sh" "${flags[@]}" "$version" < /dev/null
    fi
    edge_changed=0
    [[ $(edge_state) == "$edge_before" ]] || edge_changed=1

    if [[ -n $config ]]; then
        # La suite (base, migration, démarrage, retour arrière) est celle de la
        # version déployée : un correctif de ce script s'applique dès ce
        # déploiement, et non au suivant. La configuration, déjà appliquée, ne
        # passe pas au nouveau processus.
        for key in $keys; do unset "$key"; done
        trap - EXIT
        STUDYSEN_WORK=$work STUDYSEN_EDGE_CHANGED=$edge_changed \
            exec bash "$work/bundle/deploy/deploy.sh" --activate "$version"
    fi
fi

edge=(studysen-caddy)
[[ -e $units/studysen-cloudflared.container ]] && edge+=(studysen-cloudflared)
start_edge() {
    if ((edge_changed)); then
        systemctl restart "${edge[@]}"
    else
        systemctl start "${edge[@]}"
    fi
}

log "démarrage de la base"
systemctl start studysen-db.service
if ! database_ready; then
    log "base indisponible : rien n'a été migré ni redémarré (journalctl -u studysen-db)"
    exit 1
fi

log "migration"
promote localhost/studysen-migrate "$registry-migrate:$version"
# Un échec précédent peut avoir épuisé la limite de démarrages de l'unité.
systemctl reset-failed studysen-migrate.service 2> /dev/null || true
if ! systemctl restart studysen-migrate.service; then
    restore localhost/studysen-migrate
    log "migration échouée : l'API n'a pas été redémarrée"
    exit 1
fi

log "redémarrage de l'API"
promote localhost/studysen-api "$registry:$version"
systemctl restart studysen-api.service
start_edge
if healthy; then
    log "$version en service"
    exit 0
fi

log "API indisponible : retour à la version précédente"
restore localhost/studysen-api
if compgen -G "$work/env/*.env" > /dev/null; then
    cp -p -- "$work"/env/*.env "$etc/"
    log "configuration précédente rétablie"
fi
systemctl restart studysen-api.service
start_edge
if healthy; then
    log "version précédente rétablie"
else
    log "version précédente indisponible : intervention requise"
fi
exit 1
