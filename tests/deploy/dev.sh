#!/usr/bin/env bash
# Teste l'instance de développement partagée (deploy/dev) avec des doublures de
# podman, systemctl et du générateur Quadlet, sous une racine jetable
# (DESTDIR). openssl est réel : l'autorité et le certificat du collecteur sont
# vraiment générés puis vérifiés.
set -Eeuo pipefail
root=$(cd "$(dirname "$0")/../.." && pwd)
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT

mkdir -p "$work/bin"
cat > "$work/bin/podman" <<'STUB'
#!/usr/bin/env bash
set -euo pipefail
echo "podman $*" >> "$STATE/calls"
case "$1" in
    pull | rm | tag) ;;
    volume) [[ -f $STATE/volume ]] ;;
    create) echo bundle-container ;;
    # L'image de migration porte les fichiers de déploiement de son commit.
    cp) mkdir -p "$3/deploy" "$3/scripts" && cp -r "$ROOT/deploy/." "$3/deploy/" &&
        cp "$ROOT/scripts/roles.sql" "$ROOT/scripts/database.psql" "$ROOT/scripts/seed.sql" "$3/scripts/" ;;
    healthcheck) [[ ${DB_FAIL:-0} != 1 ]] ;;
    exec)
        if [[ " $* " == *" psql "* ]]; then
            cat > "$STATE/seed"
        elif [[ ${API_FAIL:-0} != 1 ]]; then
            echo '{"environnement":"production","status":"ok"}'
        fi ;;
esac
STUB
cat > "$work/bin/systemctl" <<'STUB'
#!/usr/bin/env bash
echo "systemctl $*" >> "$STATE/calls"
[[ "$2" == studysen-dev-migrate.service && "${MIGRATE_FAIL:-0}" == 1 && $1 == restart ]] && exit 1
exit 0
STUB
cat > "$work/bin/quadlet" <<'STUB'
#!/usr/bin/env bash
echo "quadlet $* $QUADLET_UNIT_DIRS" >> "$STATE/calls"
STUB
printf '#!/usr/bin/env bash\nexit 0\n' > "$work/bin/sleep"
for tool in useradd visudo chown; do
    cat > "$work/bin/$tool" <<STUB
#!/usr/bin/env bash
echo "$tool \$*" >> "\$STATE/calls"
STUB
done
printf '#!/usr/bin/env bash\nexit 1\n' > "$work/bin/id"
chmod +x "$work/bin/"*
export ROOT=$root

fail() { echo "échec : $*" >&2; cat "$STATE/out" >&2 2> /dev/null || true; exit 1; }
scenario() {
    export STATE="$work/state-$1" DESTDIR="$work/root-$1"
    mkdir -p "$STATE"
    : > "$STATE/calls"
}
etc() { echo "$DESTDIR/etc/studysen-dev/$1"; }
run() {
    PATH="$work/bin:$PATH" STUDYSEN_HEALTH_ATTEMPTS=2 STUDYSEN_QUADLET="$work/bin/quadlet" \
        bash "$root/deploy/dev/deploy.sh" "$@" > "$STATE/out" 2>&1
}
# pipeline reproduit l'appel SSH : --config-stdin fixé, configuration sur stdin.
pipeline() { run --config-stdin "$1" < "$STATE/config"; }
tag=dev-0123456789ab
# Jeton fictif au format d'un jeton de tunnel (JSON en base64), tiré à chaque exécution.
token() { printf 'eyJ%s' "$(od -An -tx1 -N 40 /dev/urandom | tr -d ' \n')"; }
# line MOTIF : numéro de la première ligne d'appel ; échoue si le motif est absent,
# pour qu'un appel manquant ne passe pas pour la ligne 0 dans une comparaison.
line() {
    local n
    n=$(grep -n -- "$1" "$STATE/calls" | head -1 | cut -d: -f1)
    [[ -n $n ]] || { echo "appel absent : $1" >&2; echo 999999; return; }
    echo "$n"
}

scenario tag
for bad in "" dev-0123 v1.0.0 "dev-0123456789ab; rm -rf /" dev-0123456789AB; do
    status=0; SSH_ORIGINAL_COMMAND=$bad run --config-stdin < /dev/null || status=$?
    [[ $status == 2 && ! -s $STATE/calls ]] || fail "étiquette refusable acceptée : « $bad »"
done

scenario first
first_token=$(token)
printf 'TUNNEL_TOKEN=%s\n' "$first_token" > "$STATE/config"
pipeline "$tag" || fail "premier déploiement"
grep -q "$tag en service" "$STATE/out" || fail "fin du déploiement non annoncée"
api=$(etc api.env)
for expected in APP_ENV=production IAM_EMAIL=smtp IAM_SMTP_HOST=studysen-dev-mailpit IAM_SMTP_PORT=1025 \
    IAM_SMTP_CA_FILE=/etc/studysen/relais-ca.pem IAM_TRUSTED_PROXIES=10.89.41.0/24 IAM_DOMAINS=etu.dev.studysen.fr \
    IAM_SMTP_FROM=no-reply@dev.studysen.fr; do
    grep -qx "$expected" "$api" || fail "api.env sans $expected"
done
! grep -q "^APP_ENV=dev" "$api" || fail "mode dev exposé"
relay=$(sed -n 's/^IAM_SMTP_PASSWORD=//p' "$api")
[[ ${#relay} == 48 && $(cat "$(etc mailpit/smtp-auth)") == "relais:$relay" ]] || fail "mot de passe SMTP différent entre l'API et Mailpit"
[[ $(cat "$(etc cloudflared.env)") == "TUNNEL_TOKEN=$first_token" ]] || fail "jeton du tunnel non écrit"
openssl verify -CAfile "$(etc relais-ca.pem)" "$(etc mailpit/smtp.pem)" > /dev/null 2>&1 || fail "certificat du collecteur non signé par l'autorité"
openssl x509 -noout -ext subjectAltName -in "$(etc mailpit/smtp.pem)" | grep -q "DNS:studysen-dev-mailpit" || fail "nom du collecteur absent du certificat"
for f in db.env migrate.env api.env cloudflared.env mailpit/smtp.key mailpit/smtp-auth mailpit/ui-auth; do
    [[ $(stat -c %a "$(etc "$f")") == 600 ]] || fail "$f lisible par d'autres comptes"
done
[[ $(stat -c %a "$(etc relais-ca.pem)") == 644 && $(stat -c %a "$DESTDIR/etc/studysen-dev") == 700 ]] || fail "droits de l'autorité ou du répertoire"
[[ -z $(find "$DESTDIR/etc/studysen-dev" -name 'ca.key*') ]] || fail "clé de l'autorité conservée"
[[ ! -e $DESTDIR/etc/studysen && -x $DESTDIR/usr/local/sbin/studysen-dev-deploy ]] || fail "fichiers de la production touchés ou script absent"
for call in "start studysen-dev-db.service" "healthcheck run studysen-dev-db" "reset-failed studysen-dev-migrate.service" \
    "restart studysen-dev-migrate.service" psql "restart studysen-dev-api.service"; do
    grep -q -- "$call" "$STATE/calls" || fail "appel absent : $call"
done
[[ $(line "start studysen-dev-db.service") -lt $(line "healthcheck run studysen-dev-db") &&
    $(line "healthcheck run studysen-dev-db") -lt $(line "restart studysen-dev-migrate.service") &&
    $(line "reset-failed studysen-dev-migrate.service") -lt $(line "restart studysen-dev-migrate.service") &&
    $(line "restart studysen-dev-migrate.service") -lt $(line "psql") &&
    $(line "psql") -lt $(line "restart studysen-dev-api.service") ]] || fail "ordre base, migration, données, API"
grep -q "Campus fictif" "$STATE/seed" || fail "données fictives non appliquées"
{ grep -q "restart studysen-dev-mailpit.service" "$STATE/calls" && grep -q "restart studysen-dev-cloudflared.service" "$STATE/calls"; } ||
    fail "collecteur ou tunnel non redémarrés après création"
! grep -q -- "$first_token" "$STATE/out" || fail "jeton affiché"

scenario first
cp "$api" "$STATE/api.before"
cp "$(etc mailpit/smtp.pem)" "$STATE/cert.before"
: > "$STATE/calls"
pipeline "$tag" || fail "second déploiement"
{ cmp -s "$api" "$STATE/api.before" && cmp -s "$(etc mailpit/smtp.pem)" "$STATE/cert.before"; } || fail "secrets ou certificat régénérés"
{ grep -q "start studysen-dev-mailpit.service" "$STATE/calls" && ! grep -q "restart studysen-dev-mailpit.service" "$STATE/calls" &&
    ! grep -q "restart studysen-dev-cloudflared.service" "$STATE/calls"; } || fail "redémarrage sans changement"

# Un nouveau jeton remplace l'ancien et redémarre le tunnel seulement.
second_token=$(token)
printf 'TUNNEL_TOKEN=%s\n' "$second_token" > "$STATE/config"
: > "$STATE/calls"
pipeline "$tag" || fail "changement de jeton"
[[ $(cat "$(etc cloudflared.env)") == "TUNNEL_TOKEN=$second_token" ]] || fail "nouveau jeton non appliqué"
grep -q "restart studysen-dev-cloudflared.service" "$STATE/calls" || fail "tunnel non redémarré après changement de jeton"

# Certificat proche de l'expiration : autorité et certificat renouvelés, collecteur redémarré.
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout "$work/old.key" -out "$(etc mailpit/smtp.pem)" \
    -days 1 -subj /CN=ancien 2> /dev/null
: > "$STATE/calls"
pipeline "$tag" || fail "renouvellement"
openssl verify -CAfile "$(etc relais-ca.pem)" "$(etc mailpit/smtp.pem)" > /dev/null 2>&1 || fail "certificat non renouvelé"
grep -q "restart studysen-dev-mailpit.service" "$STATE/calls" || fail "collecteur non redémarré après renouvellement"

scenario refusals
for bad in "TUNNEL_TOKEN=un-jeton-d-api-cloudflare-0123456789abcdef" "IAM_DOMAINS=etu.isen.fr" "TUNNEL_TOKEN=eyJ$(printf 'a\tb')"; do
    printf '%s\n' "$bad" > "$STATE/config"
    status=0; pipeline "$tag" || status=$?
    [[ $status != 0 && ! -e $(etc api.env) ]] || fail "configuration refusable acceptée : ${bad%%=*}"
    ! grep -q -- "${bad#*=}" "$STATE/out" || fail "valeur refusée affichée"
done
: > "$STATE/config"
status=0; pipeline "$tag" || status=$?
[[ $status != 0 && ! -e $(etc api.env) ]] || fail "premier déploiement sans jeton accepté"
touch "$STATE/volume"
printf 'TUNNEL_TOKEN=%s\n' "$(token)" > "$STATE/config"
status=0; pipeline "$tag" || status=$?
{ [[ $status != 0 ]] && grep -q "studysen-dev-db existe" "$STATE/out"; } || fail "volume orphelin accepté"

scenario database
printf 'TUNNEL_TOKEN=%s\n' "$(token)" > "$STATE/config"
status=0; DB_FAIL=1 pipeline "$tag" || status=$?
{ [[ $status == 1 ]] && ! grep -q "studysen-dev-migrate" "$STATE/calls"; } || fail "migration lancée sans base"

scenario migration
printf 'TUNNEL_TOKEN=%s\n' "$(token)" > "$STATE/config"
status=0; MIGRATE_FAIL=1 pipeline "$tag" || status=$?
{ [[ $status == 1 ]] && ! grep -q "studysen-dev-api.service" "$STATE/calls"; } || fail "API redémarrée après une migration échouée"

scenario health
printf 'TUNNEL_TOKEN=%s\n' "$(token)" > "$STATE/config"
status=0; API_FAIL=1 pipeline "$tag" || status=$?
{ [[ $status == 1 ]] && grep -q "indisponible" "$STATE/out"; } || fail "API indisponible non signalée"

scenario manual
printf 'TUNNEL_TOKEN=%s\n' "$(token)" > "$STATE/config"
pipeline "$tag" || fail "préparation du déploiement manuel"
: > "$STATE/calls"
echo "TUNNEL_TOKEN=$(token)" | run "$tag" || fail "déploiement manuel"
! grep -q "restart studysen-dev-cloudflared" "$STATE/calls" || fail "entrée standard lue hors pipeline"

scenario ci
key=$(ssh-keygen -q -t ed25519 -N '' -C studysen-dev-ci -f "$work/key" && cat "$work/key.pub")
PATH="$work/bin:$PATH" STUDYSEN_QUADLET="$work/bin/quadlet" bash "$root/deploy/dev/install.sh" --ci-key "$key" \
    > "$STATE/out" 2>&1 < /dev/null || fail "préparation pour la pipeline"
keys=$DESTDIR/home/studysen-dev-deploy/.ssh/authorized_keys
[[ $(cat "$keys") == "command=\"sudo /usr/local/sbin/studysen-dev-deploy --config-stdin \\\"\$SSH_ORIGINAL_COMMAND\\\"\",no-pty,no-port-forwarding,no-agent-forwarding,no-X11-forwarding $key" ]] ||
    fail "authorized_keys inattendu"
grep -qx 'studysen-dev-deploy ALL=(root) NOPASSWD: /usr/local/sbin/studysen-dev-deploy \*' "$DESTDIR/etc/sudoers.d/studysen-dev-deploy" ||
    fail "règle sudo"
[[ ! -e $DESTDIR/home/studysen-deploy && ! -e $DESTDIR/etc/sudoers.d/studysen-deploy && ! -e $(etc api.env) ]] ||
    fail "compte de la production touché ou instance installée par la préparation"
for bad in "$key extra words" "from=\"0.0.0.0/0\" $key" "ssh-dss AAAAB3NzaC1kc3M studysen"; do
    status=0
    PATH="$work/bin:$PATH" DESTDIR="$DESTDIR-bad" STUDYSEN_QUADLET="$work/bin/quadlet" \
        bash "$root/deploy/dev/install.sh" --ci-key "$bad" > "$STATE/out" 2>&1 < /dev/null || status=$?
    [[ $status == 2 && ! -e $DESTDIR-bad/home ]] || fail "clé refusable acceptée : ${bad:0:30}"
done

echo "Instance de développement : 9 scénarios réussis"
