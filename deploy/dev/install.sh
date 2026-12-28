#!/usr/bin/env bash
# Installe ou met à jour l'instance de développement partagée, en root.
# Elle est isolée de la production : fichiers dans /etc/studysen-dev, unités
# studysen-dev-*, réseau 10.89.41.0/24, base, tunnel et compte SSH distincts.
#
#   ./deploy/dev/install.sh --ci-key 'ssh-ed25519 …'  prépare le serveur pour la pipeline
#   ./deploy/dev/install.sh dev-0123456789ab           installation et déploiement manuels
#
# --no-deploy (utilisé par studysen-dev-deploy) installe la configuration et
# les fichiers sans activer d'image. TUNNEL_TOKEN vient de l'environnement ou
# est demandé au premier passage ; une valeur fournie remplace l'ancienne.
# Tout le reste est généré ici une seule fois et n'est jamais affiché : mots de
# passe de la base, clés IAM, autorité et certificat du collecteur, mots de
# passe SMTP et de l'interface Mailpit. DESTDIR installe sous une autre racine
# (tests) ; STUDYSEN_QUADLET désigne le générateur Quadlet.
set -Eeuo pipefail
umask 077

src=$(cd "$(dirname "$0")/../.." && pwd)
destdir=${DESTDIR:-}
etc=$destdir/etc/studysen-dev
units=$destdir/etc/containers/systemd
sbin=$destdir/usr/local/sbin
quadlet=${STUDYSEN_QUADLET:-/usr/libexec/podman/quadlet}
# Domaines fictifs : les courriels n'en sortent jamais, Mailpit les capture.
domains=${IAM_DOMAINS:-etu.dev.studysen.fr}
origin=${IAM_LINK_ORIGIN:-https://dev.studysen.fr}
sender=${IAM_SMTP_FROM:-no-reply@dev.studysen.fr}

log() { printf '%s %s\n' "$(date -u +%FT%TZ)" "$*"; }
die() { echo "$*" >&2; exit 2; }
usage="usage : deploy/dev/install.sh [--no-deploy] [--ci-key 'ssh-ed25519 …'] [dev-<12 hexadécimaux>]"

deploy=1 ci_key='' tag=''
while (($#)); do
    case $1 in
        --no-deploy) deploy=0 ;;
        --ci-key)
            (($# >= 2)) || die "$usage"
            ci_key=$2
            shift
            ;;
        dev-*)
            [[ -z $tag ]] || die "$usage"
            tag=$1
            ;;
        *) die "$usage" ;;
    esac
    shift
done
[[ -z $tag || $tag =~ ^dev-[0-9a-f]{12}$ ]] || die "$usage"
[[ -n $tag || -n $ci_key ]] || ((!deploy)) || die "$usage"

{ command -v podman && command -v systemctl && command -v openssl; } > /dev/null || die "podman, systemd et openssl sont requis"
[[ -x $quadlet ]] || die "générateur Quadlet introuvable : $quadlet (STUDYSEN_QUADLET)"

install_script() {
    install -m 0755 "$1" "$sbin/.$2.new"
    mv -f -- "$sbin/.$2.new" "$sbin/$2"
}

# --- Compte de déploiement de la pipeline ----------------------------------
# Compte distinct de studysen-deploy : la clé de développement n'ouvre que
# studysen-dev-deploy, jamais le déploiement de la production.
if [[ -n $ci_key ]]; then
    [[ $ci_key =~ ^(ssh-ed25519\ AAAAC3NzaC1lZDI1NTE5[A-Za-z0-9+/]{48}|ssh-rsa\ AAAAB3NzaC1yc2E[A-Za-z0-9+/]{100,2000}={0,2})(\ [A-Za-z0-9@._-]{1,64})?$ ]] ||
        die "--ci-key : clé publique ed25519 ou RSA attendue, sur une ligne"
    command -v ssh-keygen > /dev/null || die "ssh-keygen est requis pour vérifier --ci-key"
    read -r bits _ < <(printf '%s\n' "$ci_key" | ssh-keygen -lf - 2> /dev/null) || die "--ci-key : clé publique illisible"
    if [[ $ci_key == ssh-rsa\ * ]] && ! ((bits >= 3072)); then
        die "--ci-key : clé RSA de $bits bits, 3072 au minimum (ssh-keygen -t rsa -b 4096)"
    fi
    install -d -m 0755 "$sbin" "$destdir/etc/sudoers.d"
    install_script "$src/deploy/dev/deploy.sh" studysen-dev-deploy
    id studysen-dev-deploy > /dev/null 2>&1 ||
        useradd --system --create-home --home-dir /home/studysen-dev-deploy --shell /bin/sh studysen-dev-deploy
    sudoers=$destdir/etc/sudoers.d/studysen-dev-deploy
    printf 'studysen-dev-deploy ALL=(root) NOPASSWD: /usr/local/sbin/studysen-dev-deploy *\n' > "$sudoers.new"
    chmod 0440 "$sudoers.new"
    visudo -cqf "$sudoers.new" || { rm -f -- "$sudoers.new"; die "règle sudo invalide"; }
    mv -f -- "$sudoers.new" "$sudoers"
    home=$destdir/home/studysen-dev-deploy
    install -d -m 0700 "$home/.ssh"
    forced="command=\"sudo /usr/local/sbin/studysen-dev-deploy --config-stdin \\\"\$SSH_ORIGINAL_COMMAND\\\"\""
    printf '%s,no-pty,no-port-forwarding,no-agent-forwarding,no-X11-forwarding %s\n' "$forced" "$ci_key" \
        > "$home/.ssh/authorized_keys"
    chmod 0600 "$home/.ssh/authorized_keys"
    chown -R studysen-dev-deploy: "$home/.ssh"
    log "compte studysen-dev-deploy prêt pour la pipeline"
    [[ -n $tag ]] || ((!deploy)) || exit 0
fi

# --- Configuration ---------------------------------------------------------
domains_re='^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}(,([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63})*$'
origin_re='^https://([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$'
sender_re='^[A-Za-z0-9_+-]+(\.[A-Za-z0-9_+-]+)*@([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$'
token_re='^eyJ[A-Za-z0-9+/=_-]{29,4093}$'
[[ $domains =~ $domains_re ]] || die "IAM_DOMAINS invalide"
[[ $origin =~ $origin_re ]] || die "IAM_LINK_ORIGIN invalide"
[[ $sender =~ $sender_re ]] || die "IAM_SMTP_FROM invalide"

app_files=("$etc/db.env" "$etc/migrate.env" "$etc/api.env")
present=0
for f in "${app_files[@]}"; do [[ -e $f ]] && present=$((present + 1)); done
if ((present == 0)) && podman volume exists studysen-dev-db; then
    die "le volume studysen-dev-db existe mais pas $etc/db.env : supprimer le volume (données fictives) ou restaurer db.env"
fi
((present == 0 || present == ${#app_files[@]})) ||
    die "installation partielle : db.env, migrate.env et api.env doivent exister ensemble ou pas du tout"
new_app=$((present == 0))

# Le jeton du tunnel de développement commence par eyJ (JSON en base64) : un
# jeton d'API Cloudflare ou celui de la production collé par erreur est refusé
# dès ici, avant toute écriture, plutôt que par cloudflared au démarrage.
tunnel_update=0
if [[ -n ${TUNNEL_TOKEN:-} ]]; then
    [[ $TUNNEL_TOKEN =~ $token_re ]] || die "TUNNEL_TOKEN invalide : jeton du tunnel de développement attendu (eyJ…)"
    tunnel_update=1
elif [[ ! -e $etc/cloudflared.env ]]; then
    if [[ -t 0 ]]; then
        read -rsp "Jeton du tunnel de développement (saisie masquée) : " TUNNEL_TOKEN || die "réponse manquante : TUNNEL_TOKEN"
        echo
        [[ $TUNNEL_TOKEN =~ $token_re ]] || die "TUNNEL_TOKEN invalide : jeton du tunnel de développement attendu (eyJ…)"
        tunnel_update=1
    else
        die "TUNNEL_TOKEN requis au premier déploiement"
    fi
fi

# --- Secrets générés -------------------------------------------------------
install -d -m 0700 "$etc"
install -d -m 0700 "$etc/mailpit"
write_new() {
    local file=$1 mode=${2:-0600}
    [[ ! -e $file ]] || die "$file existe déjà"
    cat > "$file.partial"
    chmod "$mode" "$file.partial"
    mv -- "$file.partial" "$file"
    log "créé : $file"
}
hex() { od -An -tx1 -N "$1" /dev/urandom | tr -d ' \n'; }

if ((new_app)); then
    migrator=$(hex 24) api=$(hex 24) relay=$(hex 24)
    write_new "$etc/db.env" <<EOF
POSTGRES_PASSWORD=$(hex 24)
MIGRATOR_PASSWORD=$migrator
API_PASSWORD=$api
EOF
    write_new "$etc/migrate.env" <<EOF
GOOSE_DBSTRING=postgres://studysen_migrator:$migrator@/studysen?host=/run/postgresql
EOF
    write_new "$etc/api.env" <<EOF
APP_ENV=production
HTTP_PORT=8080
DATABASE_URL=postgres://studysen_api:$api@/studysen?host=/run/postgresql
IAM_TRUSTED_PROXIES=10.89.41.0/24
IAM_EMAIL=smtp
IAM_EMAIL_KEY=$(hex 32)
IAM_OTP_KEY=$(hex 32)
IAM_DOMAINS=$domains
IAM_LINK_ORIGIN=$origin
IAM_SMTP_HOST=studysen-dev-mailpit
IAM_SMTP_PORT=1025
IAM_SMTP_USER=relais
IAM_SMTP_PASSWORD=$relay
IAM_SMTP_FROM=$sender
IAM_SMTP_CA_FILE=/etc/studysen/relais-ca.pem
EOF
    # Mot de passe SMTP de l'API et mot de passe de l'interface, partagé avec
    # l'équipe mobile : sudo cat /etc/studysen-dev/mailpit/ui-auth.
    write_new "$etc/mailpit/smtp-auth" <<< "relais:$relay"
    write_new "$etc/mailpit/ui-auth" <<< "equipe:$(hex 12)"
fi

# Autorité et certificat du collecteur : régénérés s'ils manquent ou si le
# certificat expire dans moins de 30 jours. La clé de l'autorité ne sert qu'à
# signer et n'est jamais conservée.
renewed=0
if [[ ! -e $etc/mailpit/smtp.pem ]] || ! openssl x509 -checkend 2592000 -noout -in "$etc/mailpit/smtp.pem" > /dev/null 2>&1; then
    tmp=$(mktemp -d)
    openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout "$tmp/ca.key" -out "$tmp/ca.pem" \
        -days 3650 -subj '/CN=Studysen developpement relais' \
        -addext basicConstraints=critical,CA:TRUE -addext keyUsage=critical,keyCertSign 2> /dev/null
    openssl req -new -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout "$tmp/smtp.key" -out "$tmp/smtp.csr" \
        -subj '/CN=studysen-dev-mailpit' 2> /dev/null
    printf '%s\n' subjectAltName=DNS:studysen-dev-mailpit extendedKeyUsage=serverAuth \
        keyUsage=critical,digitalSignature subjectKeyIdentifier=hash authorityKeyIdentifier=keyid:always > "$tmp/ext"
    openssl x509 -req -in "$tmp/smtp.csr" -CA "$tmp/ca.pem" -CAkey "$tmp/ca.key" -CAcreateserial \
        -out "$tmp/smtp.pem" -days 825 -extfile "$tmp/ext" 2> /dev/null
    install -m 0644 "$tmp/ca.pem" "$etc/relais-ca.pem"
    install -m 0644 "$tmp/smtp.pem" "$etc/mailpit/smtp.pem"
    install -m 0600 "$tmp/smtp.key" "$etc/mailpit/smtp.key"
    rm -rf -- "$tmp"
    renewed=1
    log "autorité et certificat du collecteur générés"
fi

if ((tunnel_update)); then
    printf 'TUNNEL_TOKEN=%s\n' "$TUNNEL_TOKEN" > "$etc/cloudflared.env.partial"
    chmod 0600 "$etc/cloudflared.env.partial"
    if [[ -e $etc/cloudflared.env ]] && cmp -s "$etc/cloudflared.env" "$etc/cloudflared.env.partial"; then
        rm -f -- "$etc/cloudflared.env.partial"
        tunnel_update=0
    else
        mv -- "$etc/cloudflared.env.partial" "$etc/cloudflared.env"
        log "mis à jour : $etc/cloudflared.env (TUNNEL_TOKEN)"
    fi
fi
unset TUNNEL_TOKEN

# --- Fichiers du dépôt -----------------------------------------------------
install -d -m 0755 "$etc/initdb" "$units" "$sbin"
install -m 0644 "$src/scripts/roles.sql" "$src/scripts/database.psql" "$etc/initdb/"
install -m 0644 "$src/deploy/pg_hba.conf" "$etc/pg_hba.conf"
install -m 0644 "$src/deploy/dev/quadlet/"* "$units/"
install_script "$src/deploy/dev/deploy.sh" studysen-dev-deploy
QUADLET_UNIT_DIRS=$units "$quadlet" -dryrun > /dev/null || die "unités Quadlet invalides"
systemctl daemon-reload
# studysen-dev-deploy relit ces marqueurs pour redémarrer ce qui a changé.
printf 'tunnel=%s\nrelais=%s\n' "$tunnel_update" "$renewed" > "$etc/.changes"
log "fichiers installés"

((deploy)) || exit 0
"$sbin/studysen-dev-deploy" "$tag" < /dev/null
