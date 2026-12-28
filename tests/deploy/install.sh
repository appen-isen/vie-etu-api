#!/usr/bin/env bash
# Teste deploy/install.sh sous une racine jetable (DESTDIR), avec des doublures
# de podman, systemctl et du générateur Quadlet : aucun fichier système, aucune
# image ni service réel n'est touché.
set -Eeuo pipefail
root=$(cd "$(dirname "$0")/../.." && pwd)
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT

mkdir -p "$work/bin"
cat > "$work/bin/podman" <<'STUB'
#!/usr/bin/env bash
echo "podman $*" >> "$STATE/calls"
case "$1 ${2:-}" in
    "version "*) echo "${PODMAN_VERSION:-5.4.2}" ;;
    "volume exists") [[ -f $STATE/volume ]] ;;
    "image exists") [[ -f "$STATE/image-$(printf '%s' "$3" | tr '/:' '__')" ]] ;;
    "tag "*) : > "$STATE/image-$(printf '%s' "$3" | tr '/:' '__')" ;;
    "exec "*) echo '{"status":"ok"}' ;;
esac
STUB
cat > "$work/bin/systemctl" <<'STUB'
#!/usr/bin/env bash
echo "systemctl $*" >> "$STATE/calls"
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

# Valeurs fictives tirées à chaque exécution : aucune n'est écrite dans le dépôt.
smtp_secret=$(od -An -tx1 -N 16 /dev/urandom | tr -d ' \n')
token=$(head -c 48 /dev/urandom | base64 | tr -d '\n')
scenario() {
    export STATE="$work/state-$1" DEST="$work/root-$1"
    mkdir -p "$STATE"
    : > "$STATE/calls"
}
etc() { printf '%s/etc/studysen/%s' "$DEST" "$1"; }
value() { sed -n "s/^$2=//p" "$(etc "$1")"; }
# install lance le script avec des réponses fournies par l'environnement et
# sans terminal : une question restée sans réponse fait échouer le script.
install_run() {
    local args
    read -ra args <<< "${ARGS:-v1.0.0}"
    env PATH="$work/bin:$PATH" DESTDIR="$DEST" STUDYSEN_QUADLET="$work/bin/quadlet" STUDYSEN_HEALTH_ATTEMPTS=2 \
        STUDYSEN_DOMAIN=api.studysen.fr ACME_EMAIL=appen@studysen.fr IAM_DOMAINS=etudiant.ecole.fr,ecole.fr \
        IAM_SMTP_USER=compte@smtp-brevo.com IAM_SMTP_PASSWORD="$smtp_secret" \
        IAM_LINK_ORIGIN= IAM_SMTP_FROM= IAM_SMTP_HOST= TUNNEL_TOKEN="${TOKEN:-}" "$@" \
        bash "$root/deploy/install.sh" "${args[@]}" > "$STATE/out" 2>&1 < /dev/null
}
fail() { echo "échec : $*" >&2; cat "$STATE/out" >&2; exit 1; }

scenario usage
status=0; ARGS="latest" install_run || status=$?
[[ $status == 2 && ! -e $DEST ]] || fail "version invalide acceptée"

scenario podman
status=0; install_run PODMAN_VERSION=4.3.1 || status=$?
[[ $status == 2 && ! -e $(etc api.env) ]] || fail "Podman trop ancien accepté"

scenario answer
status=0; install_run IAM_SMTP_FROM=$'no-reply@studysen.fr\r\nBcc: x@y.fr' || status=$?
[[ $status == 2 && ! -e $(etc api.env) ]] || fail "expéditeur forgé accepté"

scenario sender
status=0; install_run IAM_SMTP_FROM='no..reply%x@studysen.fr' || status=$?
[[ $status == 2 && ! -e $(etc api.env) ]] || fail "expéditeur refusé par l'API accepté"

scenario first
install_run || fail "première installation"
for f in db.env migrate.env api.env caddy.env; do
    [[ $(stat -c %a "$(etc "$f")") == 600 ]] || fail "$f lisible par d'autres"
done
[[ $(stat -c %a "$DEST/etc/studysen") == 700 ]] || fail "répertoire de configuration ouvert"
grep -q "studysen_migrator:$(value db.env MIGRATOR_PASSWORD)@/studysen?host=/run/postgresql" "$(etc migrate.env)" ||
    fail "mot de passe du migrateur incohérent"
[[ $(value api.env DATABASE_URL) == "postgres://studysen_api:$(value db.env API_PASSWORD)@/studysen?host=/run/postgresql" ]] ||
    fail "mot de passe de l'API incohérent"
email_key=$(value api.env IAM_EMAIL_KEY)
otp_key=$(value api.env IAM_OTP_KEY)
[[ $email_key =~ ^[0-9a-f]{64}$ && $otp_key =~ ^[0-9a-f]{64}$ && $email_key != "$otp_key" ]] || fail "clés IAM"
[[ $(value db.env API_PASSWORD) =~ ^[0-9a-f]{48}$ ]] || fail "mot de passe trop faible"
[[ $(value api.env IAM_LINK_ORIGIN) == https://api.studysen.fr && $(value api.env IAM_SMTP_FROM) == no-reply@studysen.fr &&
    $(value api.env IAM_SMTP_HOST) == smtp-relay.brevo.com ]] || fail "valeurs par défaut"
for secret in "$smtp_secret" "$email_key" "$(value db.env API_PASSWORD)" "$(value db.env MIGRATOR_PASSWORD)"; do
    ! grep -qF -- "$secret" "$STATE/out" "$STATE/calls" || fail "secret affiché ou passé en argument"
done
[[ -f $DEST/etc/containers/systemd/studysen-db-socket.volume && -f $(etc pg_hba.conf) && -f $(etc Caddyfile) &&
    -x $DEST/usr/local/sbin/studysen-deploy && -f $DEST/etc/systemd/system/studysen-backup.timer ]] || fail "fichiers installés"
[[ ! -e $DEST/etc/containers/systemd/studysen-cloudflared.container ]] || fail "tunnel installé sans --tunnel"
grep -q "quadlet -dryrun $DEST/etc/containers/systemd" "$STATE/calls" || fail "unités non validées"
grep -q "podman tag ghcr.io/appen-isen/vie-etu-api:v1.0.0 localhost/studysen-api:current" "$STATE/calls" || fail "image non activée"
grep -q "systemctl start studysen-caddy" "$STATE/calls" || fail "services non démarrés"
grep -q "systemctl enable --now studysen-backup.timer studysen-restore-check.timer" "$STATE/calls" || fail "sauvegardes non activées"

# Nouveau passage : aucune question, aucun secret régénéré, déploiement contrôlé.
before=$(cat "$(etc db.env)" "$(etc api.env)" | sha256sum)
: > "$STATE/calls"
ARGS=v1.1.0 install_run STUDYSEN_DOMAIN= IAM_DOMAINS= IAM_SMTP_USER= IAM_SMTP_PASSWORD= ACME_EMAIL= || fail "mise à jour"
[[ $(cat "$(etc db.env)" "$(etc api.env)" | sha256sum) == "$before" ]] || fail "secrets régénérés"
grep -q "podman pull ghcr.io/appen-isen/vie-etu-api:v1.1.0" "$STATE/calls" || fail "mise à jour sans studysen-deploy"
grep -q "systemctl restart studysen-migrate.service" "$STATE/calls" || fail "migration absente de la mise à jour"

scenario partial
mkdir -p "$DEST/etc/studysen" && : > "$(etc db.env)"
status=0; install_run || status=$?
[[ $status == 2 && ! -e $(etc api.env) ]] || fail "installation partielle complétée"

scenario volume
: > "$STATE/volume"
status=0; install_run || status=$?
[[ $status == 2 && ! -e $(etc db.env) ]] || fail "volume existant réinitialisé avec de nouveaux mots de passe"

scenario tunnel
status=0; ARGS="--tunnel v1.0.0" install_run || status=$?
[[ $status == 2 ]] || fail "tunnel sans jeton accepté"
TOKEN=$token ARGS="--tunnel v1.0.0" install_run ACME_EMAIL= || fail "installation avec tunnel"
[[ $(value cloudflared.env TUNNEL_TOKEN) == "$token" && ! -e $(etc caddy.env) && -f $(etc Caddyfile.tunnel) &&
    -f $DEST/etc/containers/systemd/studysen-cloudflared.container ]] || fail "fichiers du tunnel"
grep -q "PublishPort" "$DEST/etc/containers/systemd/studysen-caddy.container" && fail "Caddy publié malgré le tunnel"
grep -q "systemctl start studysen-caddy studysen-cloudflared" "$STATE/calls" || fail "tunnel non démarré"
! grep -qF -- "$token" "$STATE/out" "$STATE/calls" || fail "jeton du tunnel affiché"
# Retour à Caddy exposé.
install_run || fail "retour à Caddy exposé"
[[ ! -e $DEST/etc/containers/systemd/studysen-cloudflared.container && -f $(etc caddy.env) ]] || fail "unité du tunnel conservée"
grep -q "PublishPort=443:443" "$DEST/etc/containers/systemd/studysen-caddy.container" || fail "Caddy exposé non rétabli"

# Mise à jour d'une valeur par l'environnement (chemin de la pipeline).
scenario update
install_run || fail "installation avant mise à jour"
generated=$(grep -E '^(DATABASE_URL|IAM_EMAIL_KEY|IAM_OTP_KEY)=' "$(etc api.env)")
db=$(cat "$(etc db.env)")
new_secret=$(od -An -tx1 -N 16 /dev/urandom | tr -d ' \n')
install_run IAM_SMTP_PASSWORD="$new_secret" IAM_DOMAINS=ecole.fr || fail "mise à jour d'une valeur"
[[ $(value api.env IAM_SMTP_PASSWORD) == "$new_secret" && $(value api.env IAM_DOMAINS) == ecole.fr ]] ||
    fail "valeurs fournies non appliquées"
[[ $(grep -E '^(DATABASE_URL|IAM_EMAIL_KEY|IAM_OTP_KEY)=' "$(etc api.env)") == "$generated" && $(cat "$(etc db.env)") == "$db" ]] ||
    fail "secrets générés modifiés par une mise à jour"
[[ $(stat -c %a "$(etc api.env)") == 600 ]] || fail "api.env ouvert après mise à jour"
! grep -qF -- "$new_secret" "$STATE/out" || fail "nouveau secret affiché"
before=$(cat "$(etc api.env)")
status=0; install_run IAM_DOMAINS='ecole.fr;rm -rf /' || status=$?
[[ $status == 2 && $(cat "$(etc api.env)") == "$before" ]] || fail "mise à jour invalide appliquée"

# Préparation du serveur pour la pipeline : compte limité, aucun secret créé.
scenario ci
# Vraies clés publiques, générées pour le test : install.sh les décode.
keygen() { ssh-keygen -q -t "$1" ${2:+-b "$2"} -N '' -C studysen-ci -f "$work/key-$1${2:-}" && cat "$work/key-$1${2:-}.pub"; }
key=$(keygen ed25519)
rsa=$(keygen rsa 3072)
weak_rsa=$(keygen rsa 2048)
truncated=${rsa:0:200}
status=0; ARGS="--ci-key" install_run || status=$?
[[ $status == 2 && ! -e $DEST ]] || fail "option --ci-key sans valeur acceptée"
env PATH="$work/bin:$PATH" DESTDIR="$DEST" STUDYSEN_QUADLET="$work/bin/quadlet" \
    bash "$root/deploy/install.sh" --ci-key "$key" > "$STATE/out" 2>&1 < /dev/null || fail "préparation pour la pipeline"
keys=$DEST/home/studysen-deploy/.ssh/authorized_keys
[[ $(cat "$keys") == "command=\"sudo /usr/local/sbin/studysen-deploy --config-stdin \\\"\$SSH_ORIGINAL_COMMAND\\\"\",no-pty,no-port-forwarding,no-agent-forwarding,no-X11-forwarding $key" ]] ||
    fail "authorized_keys inattendu : $(cat "$keys")"
[[ $(stat -c %a "$keys") == 600 && $(stat -c %a "$DEST/etc/sudoers.d/studysen-deploy") == 440 ]] || fail "droits du compte de déploiement"
grep -qx 'studysen-deploy ALL=(root) NOPASSWD: /usr/local/sbin/studysen-deploy \*' "$DEST/etc/sudoers.d/studysen-deploy" || fail "règle sudo"
{ grep -q "useradd --system" "$STATE/calls" && grep -q "visudo -cqf" "$STATE/calls"; } || fail "compte ou règle sudo non vérifiés"
[[ -x $DEST/usr/local/sbin/studysen-deploy && ! -e $(etc api.env) ]] || fail "préparation : fichiers inattendus"
! grep -q "podman pull" "$STATE/calls" || fail "déploiement lancé par la préparation"
for bad in "ssh-rsa AAAAB3NzaC1yc2E studysen" "$truncated" "$weak_rsa" "$key"$'\ncommand="sh"' "$key extra words" \
    "from=\"0.0.0.0/0\" $key" "ssh-dss AAAAB3NzaC1kc3M studysen"; do
    status=0
    env PATH="$work/bin:$PATH" DESTDIR="$DEST-bad" STUDYSEN_QUADLET="$work/bin/quadlet" \
        bash "$root/deploy/install.sh" --ci-key "$bad" > "$STATE/out" 2>&1 < /dev/null || status=$?
    [[ $status == 2 && ! -e $DEST-bad/home ]] || fail "clé refusable acceptée : ${bad:0:30}"
done
grep -q "3072 au minimum" <(env PATH="$work/bin:$PATH" DESTDIR="$DEST-bad" STUDYSEN_QUADLET="$work/bin/quadlet" \
    bash "$root/deploy/install.sh" --ci-key "$weak_rsa" 2>&1 < /dev/null) || fail "clé RSA faible sans explication"

# Clé RSA d'au moins 3072 bits : acceptée, avec la même commande imposée.
scenario ci-rsa
env PATH="$work/bin:$PATH" DESTDIR="$DEST" STUDYSEN_QUADLET="$work/bin/quadlet" \
    bash "$root/deploy/install.sh" --ci-key "$rsa" > "$STATE/out" 2>&1 < /dev/null || fail "clé RSA 3072 refusée"
[[ $(cat "$DEST/home/studysen-deploy/.ssh/authorized_keys") == *"--config-stdin"*",no-pty,"*" $rsa" ]] ||
    fail "authorized_keys RSA inattendu"

echo "Installation : 13 scénarios réussis"
