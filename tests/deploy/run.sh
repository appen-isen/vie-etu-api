#!/usr/bin/env bash
# Teste deploy/deploy.sh avec des doublures de podman, systemctl et du
# générateur Quadlet, sous une racine jetable (DESTDIR) : aucune image, aucun
# service ni fichier système réel n'est touché.
set -Eeuo pipefail
root=$(cd "$(dirname "$0")/../.." && pwd)
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
registry=ghcr.io/appen-isen/vie-etu-api

mkdir -p "$work/bin"
cat > "$work/bin/podman" <<'STUB'
#!/usr/bin/env bash
set -euo pipefail
echo "podman $*" >> "$STATE/calls"
key() { printf '%s' "$1" | tr '/:' '__'; }
case "$1" in
    pull) ;;
    version) echo 5.4.2 ;;
    volume) [[ -f $STATE/volume ]] ;;
    create) echo bundle-container ;;
    # L'image de migration porte les fichiers de déploiement de sa version.
    cp) mkdir -p "$3/deploy" "$3/scripts" && cp -r "$ROOT/deploy/." "$3/deploy/" &&
        cp "$ROOT/scripts/roles.sql" "$ROOT/scripts/database.psql" "$3/scripts/" &&
        # Simule une version dont le script de déploiement a changé.
        sed -i 's/^log "démarrage de la base"$/log "script de la version déployée${IAM_SMTP_PASSWORD:+ avec la configuration}"; &/' "$3/deploy/deploy.sh" ;;
    rm) ;;
    healthcheck) [[ ${DB_FAIL:-0} != 1 ]] ;;
    image)
        if [[ $2 == inspect ]]; then
            # Étiquette de version de l'image désignée par le tag.
            source=$(cat "$STATE/tags/$(key "$3")" 2>/dev/null) || exit 1
            echo "${source##*:}"
        else
            [[ -f "$STATE/tags/$(key "$3")" ]]
        fi ;;
    tag)
        source=$2
        [[ -f "$STATE/tags/$(key "$2")" ]] && source=$(cat "$STATE/tags/$(key "$2")")
        printf '%s' "$source" > "$STATE/tags/$(key "$3")" ;;
    exec)
        current=$(cat "$STATE/tags/$(key localhost/studysen-api:current)" 2>/dev/null || true)
        [[ "$current" == "$HEALTHY" ]] && echo '{"status":"ok"}' || true ;;
esac
STUB
cat > "$work/bin/systemctl" <<'STUB'
#!/usr/bin/env bash
echo "systemctl $*" >> "$STATE/calls"
[[ "$2" == studysen-migrate.service && "${MIGRATE_FAIL:-0}" == 1 ]] && exit 1
exit 0
STUB
printf '#!/usr/bin/env bash\nexit 0\n' > "$work/bin/sleep"
printf '#!/usr/bin/env bash\nexit 0\n' > "$work/bin/quadlet"
export ROOT=$root
chmod +x "$work/bin/"*

# scenario prépare un état neuf, avec éventuellement une version en service.
scenario() {
    export STATE="$work/state-$1" DESTDIR="$work/root-$1"
    mkdir -p "$STATE/tags"
    : > "$STATE/calls"
    if [[ -n "${2:-}" ]]; then
        printf '%s' "$registry:$2" > "$STATE/tags/localhost_studysen-api_current"
        printf '%s' "$registry-migrate:$2" > "$STATE/tags/localhost_studysen-migrate_current"
    fi
}
tag() { cat "$STATE/tags/$(printf '%s' "$1" | tr '/:' '__')"; }
deploy() {
    PATH="$work/bin:$PATH" STUDYSEN_HEALTH_ATTEMPTS=2 bash "$root/deploy/deploy.sh" "$@" > "$STATE/out" 2>&1 < /dev/null
}
# pipeline reproduit l'appel SSH : --config-stdin fixé, configuration sur stdin.
pipeline() {
    PATH="$work/bin:$PATH" STUDYSEN_HEALTH_ATTEMPTS=2 STUDYSEN_QUADLET="$work/bin/quadlet" \
        bash "$root/deploy/deploy.sh" --config-stdin "$1" > "$STATE/out" 2>&1 < "$STATE/config"
}
smtp_secret=$(od -An -tx1 -N 16 /dev/urandom | tr -d ' \n')
config() {
    printf '%s\n' STUDYSEN_DOMAIN=api.studysen.fr ACME_EMAIL=appen@studysen.fr IAM_DOMAINS=etudiant.ecole.fr \
        IAM_SMTP_FROM=no-reply@studysen.fr IAM_SMTP_USER=compte@smtp-brevo.com "IAM_SMTP_PASSWORD=$smtp_secret" "$@" \
        > "$STATE/config"
}
env_file() { printf '%s/etc/studysen/%s' "$DESTDIR" "$1"; }
fail() { echo "échec : $*" >&2; cat "$STATE/out" >&2; exit 1; }

scenario invalid
status=0; deploy "latest" || status=$?
[[ $status == 2 && ! -s "$STATE/calls" ]] || fail "version invalide acceptée"

scenario injection
status=0; SSH_ORIGINAL_COMMAND='v1.0.0; rm -rf /' deploy || status=$?
[[ $status == 2 && ! -s "$STATE/calls" ]] || fail "commande SSH injectée acceptée"

scenario first
HEALTHY="$registry:v1.0.0" SSH_ORIGINAL_COMMAND=v1.0.0 deploy || fail "premier déploiement"
[[ $(tag localhost/studysen-api:current) == "$registry:v1.0.0" ]] || fail "API non promue"
[[ ! -f "$STATE/tags/localhost_studysen-api_previous" ]] || fail "version précédente inventée"
! grep -q "version en service avant" "$STATE/out" || fail "version en service inventée au premier déploiement"
grep -q "systemctl restart studysen-migrate.service" "$STATE/calls" || fail "migration absente"
[[ $(grep -n "start studysen-db.service" "$STATE/calls" | cut -d: -f1) -lt $(grep -n "healthcheck run studysen-db" "$STATE/calls" | head -1 | cut -d: -f1) &&
    $(grep -n "healthcheck run studysen-db" "$STATE/calls" | tail -1 | cut -d: -f1) -lt $(grep -n "restart studysen-migrate.service" "$STATE/calls" | cut -d: -f1) ]] ||
    fail "migration lancée sans attendre la base"
[[ $(grep -n "restart studysen-migrate.service" "$STATE/calls" | cut -d: -f1) -lt $(grep -n api.service "$STATE/calls" | cut -d: -f1) ]] ||
    fail "API redémarrée avant la migration"
# Une limite de démarrages épuisée par un échec précédent ne bloque pas la migration.
{ grep -q "reset-failed studysen-migrate.service" "$STATE/calls" &&
    [[ $(grep -n "reset-failed studysen-migrate.service" "$STATE/calls" | cut -d: -f1) -lt $(grep -n "restart studysen-migrate.service" "$STATE/calls" | cut -d: -f1) ]]; } ||
    fail "compteur de démarrages de la migration non remis à zéro"

scenario database v1.0.0
status=0; DB_FAIL=1 HEALTHY="$registry:v1.1.0" deploy v1.1.0 || status=$?
[[ $status == 1 ]] || fail "base indisponible ignorée"
! grep -q "restart studysen-migrate" "$STATE/calls" || fail "migration lancée avant que la base soit prête"
[[ $(tag localhost/studysen-migrate:current) == "$registry-migrate:v1.0.0" ]] || fail "migrateur promu malgré la base indisponible"

scenario upgrade v1.0.0
HEALTHY="$registry:v1.1.0" deploy v1.1.0 || fail "mise à jour"
[[ $(tag localhost/studysen-api:current) == "$registry:v1.1.0" && $(tag localhost/studysen-api:previous) == "$registry:v1.0.0" ]] ||
    fail "tags après mise à jour"
grep -q "version en service avant le déploiement : v1.0.0$" "$STATE/out" || fail "version en service non annoncée à la pipeline"

scenario migration v1.0.0
status=0; MIGRATE_FAIL=1 HEALTHY="$registry:v1.1.0" deploy v1.1.0 || status=$?
[[ $status == 1 ]] || fail "échec de migration ignoré"
[[ $(tag localhost/studysen-migrate:current) == "$registry-migrate:v1.0.0" ]] || fail "migrateur non restauré"
[[ $(tag localhost/studysen-api:current) == "$registry:v1.0.0" ]] || fail "API modifiée malgré la migration échouée"
! grep -q "studysen-api.service" "$STATE/calls" || fail "API redémarrée malgré la migration échouée"

scenario rollback v1.0.0
status=0; HEALTHY="$registry:v1.0.0" deploy v1.1.0 || status=$?
[[ $status == 1 ]] || fail "API indisponible acceptée"
[[ $(tag localhost/studysen-api:current) == "$registry:v1.0.0" ]] || fail "retour arrière absent"
[[ $(grep -c "restart studysen-api.service" "$STATE/calls") == 2 ]] || fail "redémarrages du retour arrière"
grep -q "version précédente rétablie" "$STATE/out" || fail "retour arrière non vérifié"

scenario forbidden v1.0.0
config PATH=/tmp/evil
status=0; pipeline v1.1.0 || status=$?
[[ $status == 2 && ! -s "$STATE/calls" ]] || fail "clé de configuration non autorisée acceptée"
! grep -q /tmp/evil "$STATE/out" || fail "valeur rejetée affichée"

scenario control v1.0.0
config $'IAM_SMTP_FROM=no-reply@studysen.fr\rBcc: x@y.fr'
status=0; pipeline v1.1.0 || status=$?
[[ $status == 2 && ! -s "$STATE/calls" ]] || fail "caractère de contrôle accepté"

scenario invalid-value
config IAM_DOMAINS=pas_un_domaine
status=0; pipeline v1.0.0 || status=$?
[[ $status == 2 && ! -e $(env_file api.env) ]] || fail "valeur invalide appliquée"
! grep -q "restart studysen-migrate" "$STATE/calls" || fail "migration malgré une configuration invalide"

scenario pipeline-first
config
HEALTHY="$registry:v1.0.0" pipeline v1.0.0 || fail "premier déploiement par la pipeline"
[[ $(stat -c %a "$(env_file api.env)") == 600 ]] || fail "api.env créé sans protection"
grep -qx "IAM_DOMAINS=etudiant.ecole.fr" "$(env_file api.env)" || fail "configuration non appliquée"
grep -q "^IAM_EMAIL_KEY=[0-9a-f]\{64\}$" "$(env_file api.env)" || fail "clés IAM non générées sur le serveur"
[[ -f $DESTDIR/etc/containers/systemd/studysen-db-socket.volume ]] || fail "unités de la version non installées"
grep -q "podman cp bundle-container:/bundle/. " "$STATE/calls" || fail "fichiers non extraits de l'image de migration"
grep -q "script de la version déployée$" "$STATE/out" || fail "activation par l'ancien script, ou configuration transmise au nouveau"
grep -q "systemctl restart studysen-caddy" "$STATE/calls" || fail "Caddy non démarré"
! grep -qF -- "$smtp_secret" "$STATE/out" "$STATE/calls" || fail "secret affiché"

# Mise à jour de la configuration : seule la clé changée bouge.
secrets=$(grep -E '^(DATABASE_URL|IAM_EMAIL_KEY|IAM_OTP_KEY)=' "$(env_file api.env)")
config IAM_DOMAINS=etudiant.ecole.fr,ecole.fr
: > "$STATE/calls"
HEALTHY="$registry:v1.1.0" pipeline v1.1.0 || fail "mise à jour de configuration"
grep -qx "IAM_DOMAINS=etudiant.ecole.fr,ecole.fr" "$(env_file api.env)" || fail "nouvelle valeur absente"
[[ $(grep -E '^(DATABASE_URL|IAM_EMAIL_KEY|IAM_OTP_KEY)=' "$(env_file api.env)") == "$secrets" ]] || fail "secrets générés modifiés"
grep -q "systemctl start studysen-caddy" "$STATE/calls" || fail "Caddy redémarré sans changement"

# Échec de santé : image et configuration précédentes rétablies.
before=$(cat "$(env_file api.env)")
config IAM_DOMAINS=autre.ecole.fr
HEALTHY="$registry:v1.1.0" pipeline v1.2.0 && fail "API indisponible acceptée"
[[ $(cat "$(env_file api.env)") == "$before" ]] || fail "configuration précédente non rétablie"
[[ $(tag localhost/studysen-api:current) == "$registry:v1.1.0" ]] || fail "image précédente non rétablie"

# Bascule vers le tunnel par la configuration.
config STUDYSEN_MODE=tunnel TUNNEL_TOKEN="$(head -c 48 /dev/urandom | base64 | tr -d '\n')"
: > "$STATE/calls"
HEALTHY="$registry:v1.3.0" pipeline v1.3.0 || fail "bascule vers le tunnel"
[[ -f $DESTDIR/etc/containers/systemd/studysen-cloudflared.container ]] || fail "unité du tunnel absente"
grep -q "systemctl restart studysen-caddy studysen-cloudflared" "$STATE/calls" || fail "tunnel non démarré"

scenario activate-direct
status=0; STUDYSEN_WORK=/nonexistent STUDYSEN_EDGE_CHANGED=1 deploy --activate v1.0.0 || status=$?
[[ $status == 2 && ! -s "$STATE/calls" ]] || fail "--activate accepté sans déploiement en cours"
status=0; SSH_ORIGINAL_COMMAND="--activate v1.0.0" deploy --config-stdin || status=$?
[[ $status == 2 && ! -s "$STATE/calls" ]] || fail "--activate accessible par la clé de la pipeline"

scenario manual-stdin v1.0.0
# À la main, l'entrée standard n'est jamais lue : pas de blocage, pas de configuration.
HEALTHY="$registry:v1.1.0" PATH="$work/bin:$PATH" STUDYSEN_HEALTH_ATTEMPTS=2 \
    bash "$root/deploy/deploy.sh" v1.1.0 > "$STATE/out" 2>&1 <<< "IAM_DOMAINS=pirate.fr" || fail "déploiement manuel"
{ [[ ! -e $(env_file api.env) ]] && ! grep -q "podman create" "$STATE/calls"; } || fail "entrée standard lue sans --config-stdin"

echo "Déploiement : 15 scénarios réussis"
