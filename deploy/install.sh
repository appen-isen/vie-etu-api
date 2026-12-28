#!/usr/bin/env bash
# Installe ou met à jour Studysen sur le serveur, en root.
#
#   ./deploy/install.sh v0.1.0                    installation manuelle, Caddy exposé
#   ./deploy/install.sh --tunnel v0.1.0           installation manuelle, Cloudflare Tunnel
#   ./deploy/install.sh --ci-key 'ssh-ed25519 …'  prépare le serveur pour la pipeline,
#                                                 qui fait elle-même le premier déploiement
#
# Configuration : chaque valeur peut venir de la variable d'environnement du
# même nom ; sinon elle est demandée au premier passage. Une valeur fournie
# par l'environnement remplace la valeur enregistrée : c'est ainsi que la
# pipeline applique la configuration tenue dans GitHub. Les mots de passe de
# la base et les clés IAM sont générés ici, une seule fois, et ne sont jamais
# affichés ni remplacés.
#
# --no-deploy (utilisé par studysen-deploy) installe la configuration et les
# fichiers sans activer de version. DESTDIR installe sous une autre racine
# (tests) ; STUDYSEN_QUADLET désigne le générateur Quadlet s'il n'est pas à
# l'emplacement habituel.
set -Eeuo pipefail
umask 077

src=$(cd "$(dirname "$0")/.." && pwd)
destdir=${DESTDIR:-}
etc=$destdir/etc/studysen
units=$destdir/etc/containers/systemd
systemd_dir=$destdir/etc/systemd/system
sbin=$destdir/usr/local/sbin
quadlet=${STUDYSEN_QUADLET:-/usr/libexec/podman/quadlet}

log() { printf '%s %s\n' "$(date -u +%FT%TZ)" "$*"; }
die() { echo "$*" >&2; exit 2; }
usage="usage : install.sh [--tunnel] [--no-deploy] [--ci-key 'ssh-ed25519 …'] [vX.Y.Z]"

tunnel=0 deploy=1 ci_key='' version=''
while (($#)); do
    case $1 in
        --tunnel) tunnel=1 ;;
        --no-deploy) deploy=0 ;;
        --ci-key)
            (($# >= 2)) || die "$usage"
            ci_key=$2
            shift
            ;;
        v*)
            [[ -z $version ]] || die "$usage"
            version=$1
            ;;
        *) die "$usage" ;;
    esac
    shift
done
if [[ -n $version ]]; then
    [[ $version =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "$usage"
elif [[ -z $ci_key || $tunnel == 1 ]] && ((deploy)); then
    # Sans version, seul --ci-key (ou --no-deploy) a un sens.
    die "$usage"
fi

# --- Prérequis -------------------------------------------------------------
{ command -v podman && command -v systemctl; } > /dev/null || die "podman et systemd sont requis"
podman_version=$(podman version --format '{{.Client.Version}}')
IFS=. read -r major minor _ <<< "$podman_version"
((major > 4 || (major == 4 && minor >= 4))) || die "Podman 4.4 ou plus récent requis (trouvé : $podman_version)"
[[ -x $quadlet ]] || die "générateur Quadlet introuvable : $quadlet (STUDYSEN_QUADLET)"

# install_script installe par renommage atomique : studysen-deploy peut être
# en cours d'exécution quand il installe sa propre nouvelle version.
install_script() {
    install -m 0755 "$1" "$sbin/.$2.new"
    mv -f -- "$sbin/.$2.new" "$sbin/$2"
}

# --- Compte de déploiement de la pipeline ----------------------------------
if [[ -n $ci_key ]]; then
    # Une seule ligne, sans option (from=, command=…) ni caractère spécial :
    # la commande imposée est ajoutée ici, jamais fournie par l'appelant.
    [[ $ci_key =~ ^(ssh-ed25519\ AAAAC3NzaC1lZDI1NTE5[A-Za-z0-9+/]{48}|ssh-rsa\ AAAAB3NzaC1yc2E[A-Za-z0-9+/]{100,2000}={0,2})(\ [A-Za-z0-9@._-]{1,64})?$ ]] ||
        die "--ci-key : clé publique ed25519 ou RSA attendue, sur une ligne"
    # ssh-keygen décode la clé et en donne la taille : une clé tronquée ou une
    # clé RSA de moins de 3072 bits est refusée.
    command -v ssh-keygen > /dev/null || die "ssh-keygen est requis pour vérifier --ci-key"
    read -r bits _ < <(printf '%s\n' "$ci_key" | ssh-keygen -lf - 2> /dev/null) || die "--ci-key : clé publique illisible"
    if [[ $ci_key == ssh-rsa\ * ]] && ! ((bits >= 3072)); then
        die "--ci-key : clé RSA de $bits bits, 3072 au minimum (ssh-keygen -t rsa -b 4096)"
    fi
    install -d -m 0755 "$sbin" "$destdir/etc/sudoers.d"
    install_script "$src/deploy/deploy.sh" studysen-deploy
    id studysen-deploy > /dev/null 2>&1 ||
        useradd --system --create-home --home-dir /home/studysen-deploy --shell /bin/sh studysen-deploy
    sudoers=$destdir/etc/sudoers.d/studysen-deploy
    printf 'studysen-deploy ALL=(root) NOPASSWD: /usr/local/sbin/studysen-deploy *\n' > "$sudoers.new"
    chmod 0440 "$sudoers.new"
    visudo -cqf "$sudoers.new" || { rm -f -- "$sudoers.new"; die "règle sudo invalide"; }
    mv -f -- "$sudoers.new" "$sudoers"
    home=$destdir/home/studysen-deploy
    install -d -m 0700 "$home/.ssh"
    # La clé n'ouvre que studysen-deploy : la version pour seul argument choisi à
    # distance, la configuration sur l'entrée standard.
    forced="command=\"sudo /usr/local/sbin/studysen-deploy --config-stdin \\\"\$SSH_ORIGINAL_COMMAND\\\"\""
    printf '%s,no-pty,no-port-forwarding,no-agent-forwarding,no-X11-forwarding %s\n' "$forced" "$ci_key" \
        > "$home/.ssh/authorized_keys"
    chmod 0600 "$home/.ssh/authorized_keys"
    chown -R studysen-deploy: "$home/.ssh"
    log "compte studysen-deploy prêt pour la pipeline"
    [[ -n $version ]] || ((!deploy)) || exit 0
fi

# --- Configuration ---------------------------------------------------------
domain_re='^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$'
domains_re='^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}(,([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63})*$'
mail_re='^[A-Za-z0-9._%+-]+@([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$'
# Même règle que l'API (internal/config/email.go) pour l'expéditeur.
sender_re='^[A-Za-z0-9_+-]+(\.[A-Za-z0-9_+-]+)*@([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$'
origin_re='^https://([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$'
secret_re='^[[:graph:]]{8,512}$'
token_re='^[A-Za-z0-9+/=_-]{32,4096}$'

# ask VARIABLE "question" regex [défaut] [secret] : une valeur présente dans
# l'environnement évite la question, mais reste validée.
ask() {
    local name=$1 prompt=$2 pattern=$3 default=${4:-} secret=${5:-} answer
    if [[ -n ${!name:-} ]]; then
        answer=${!name}
    elif [[ ! -t 0 && -n $default ]]; then
        # Sans terminal (pipeline, automatisation), la valeur par défaut s'applique.
        answer=$default
    else
        while :; do
            if [[ -n $secret ]]; then
                read -rsp "$prompt : " answer || die "réponse manquante : $name"
                echo
            else
                read -rp "$prompt${default:+ [$default]} : " answer || die "réponse manquante : $name"
            fi
            answer=${answer:-$default}
            [[ $answer =~ $pattern ]] && break
            echo "valeur invalide" >&2
        done
    fi
    [[ $answer =~ $pattern ]] || die "$name invalide"
    printf -v "$name" '%s' "$answer"
}
# given VARIABLE regex valide une valeur fournie pour mettre à jour un fichier
# existant ; il échoue si elle est absente.
given() {
    [[ -n ${!1:-} ]] || return 1
    [[ ${!1} =~ $2 ]] || die "$1 invalide"
}

app_files=("$etc/db.env" "$etc/migrate.env" "$etc/api.env")
present=0
for f in "${app_files[@]}"; do [[ -e $f ]] && present=$((present + 1)); done
if ((present == 0)) && podman volume exists studysen-db; then
    die "le volume studysen-db existe mais pas $etc/db.env : ses mots de passe sont inconnus. Restaurer db.env ou supprimer le volume volontairement."
fi
((present == 0 || present == ${#app_files[@]})) ||
    die "installation partielle : db.env, migrate.env et api.env doivent exister ensemble ou pas du tout"
new_app=$((present == 0))
new_caddy=0 new_tunnel=0
if ((tunnel)); then
    [[ -e $etc/cloudflared.env ]] || new_tunnel=1
else
    [[ -e $etc/caddy.env ]] || new_caddy=1
fi

# Toutes les validations précèdent toute écriture.
api_updates=() caddy_updates=() tunnel_updates=()
if ((new_app || new_caddy)); then
    ask STUDYSEN_DOMAIN "Nom public de l'API (ex. api.studysen.fr)" "$domain_re"
elif given STUDYSEN_DOMAIN "$domain_re" && ((!tunnel)); then
    caddy_updates+=(STUDYSEN_DOMAIN)
fi
if ((new_caddy)); then
    ask ACME_EMAIL "Adresse de contact Let's Encrypt" "$mail_re"
elif ((!tunnel)) && given ACME_EMAIL "$mail_re"; then
    caddy_updates+=(ACME_EMAIL)
fi
if ((new_app)); then
    ask IAM_DOMAINS "Domaines des adresses étudiantes, séparés par des virgules" "$domains_re"
    ask IAM_LINK_ORIGIN "Origine HTTPS des liens de connexion" "$origin_re" "https://$STUDYSEN_DOMAIN"
    apex=$STUDYSEN_DOMAIN
    [[ ${apex#*.} == *.* ]] && apex=${apex#*.}
    ask IAM_SMTP_FROM "Expéditeur des courriels (domaine authentifié chez le relais)" "$sender_re" "no-reply@$apex"
    ask IAM_SMTP_HOST "Relais SMTP (TLS implicite, port 465)" "$domain_re" smtp-relay.brevo.com
    ask IAM_SMTP_USER "Identifiant SMTP" "$secret_re"
    ask IAM_SMTP_PASSWORD "Clé SMTP (saisie masquée)" "$secret_re" "" secret
else
    given IAM_DOMAINS "$domains_re" && api_updates+=(IAM_DOMAINS)
    given IAM_LINK_ORIGIN "$origin_re" && api_updates+=(IAM_LINK_ORIGIN)
    given IAM_SMTP_FROM "$sender_re" && api_updates+=(IAM_SMTP_FROM)
    given IAM_SMTP_HOST "$domain_re" && api_updates+=(IAM_SMTP_HOST)
    given IAM_SMTP_USER "$secret_re" && api_updates+=(IAM_SMTP_USER)
    given IAM_SMTP_PASSWORD "$secret_re" && api_updates+=(IAM_SMTP_PASSWORD)
fi
if ((new_tunnel)); then
    ask TUNNEL_TOKEN "Jeton du tunnel Cloudflare (saisie masquée)" "$token_re" "" secret
elif ((tunnel)) && given TUNNEL_TOKEN "$token_re"; then
    tunnel_updates+=(TUNNEL_TOKEN)
fi

# --- Fichiers d'environnement ----------------------------------------------
install -d -m 0700 "$etc"
# write_new écrit un fichier 0600 de façon atomique, sans jamais remplacer un
# fichier existant.
write_new() {
    local file=$1
    [[ ! -e $file ]] || die "$file existe déjà"
    cat > "$file.partial"
    chmod 0600 "$file.partial"
    mv -- "$file.partial" "$file"
    log "créé : $file"
}
# set_keys FICHIER CLÉ… remplace la valeur des clés données, lues dans les
# variables du même nom ; les autres lignes, dont les secrets générés, restent.
set_keys() {
    local file=$1 key line
    shift
    local -A wanted=()
    for key; do wanted[$key]=1; done
    while IFS= read -r line || [[ -n $line ]]; do
        key=${line%%=*}
        if [[ -n ${wanted[$key]:-} ]]; then
            printf '%s=%s\n' "$key" "${!key}"
            unset "wanted[$key]"
        else
            printf '%s\n' "$line"
        fi
    done < "$file" > "$file.partial"
    for key in "${!wanted[@]}"; do printf '%s=%s\n' "$key" "${!key}" >> "$file.partial"; done
    chmod 0600 "$file.partial"
    if cmp -s "$file" "$file.partial"; then
        rm -f -- "$file.partial"
    else
        mv -- "$file.partial" "$file"
        log "mis à jour : $file ($*)"
    fi
}
hex() { od -An -tx1 -N "$1" /dev/urandom | tr -d ' \n'; }

if ((new_app)); then
    migrator=$(hex 24)
    api=$(hex 24)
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
IAM_TRUSTED_PROXIES=10.89.40.0/24
IAM_EMAIL=smtp
IAM_EMAIL_KEY=$(hex 32)
IAM_OTP_KEY=$(hex 32)
IAM_DOMAINS=$IAM_DOMAINS
IAM_LINK_ORIGIN=$IAM_LINK_ORIGIN
IAM_SMTP_HOST=$IAM_SMTP_HOST
IAM_SMTP_PORT=465
IAM_SMTP_USER=$IAM_SMTP_USER
IAM_SMTP_PASSWORD=$IAM_SMTP_PASSWORD
IAM_SMTP_FROM=$IAM_SMTP_FROM
EOF
    unset migrator api
elif ((${#api_updates[@]})); then
    set_keys "$etc/api.env" "${api_updates[@]}"
fi
if ((new_caddy)); then
    write_new "$etc/caddy.env" <<EOF
STUDYSEN_DOMAIN=$STUDYSEN_DOMAIN
ACME_EMAIL=$ACME_EMAIL
EOF
elif ((${#caddy_updates[@]})); then
    set_keys "$etc/caddy.env" "${caddy_updates[@]}"
fi
if ((new_tunnel)); then
    write_new "$etc/cloudflared.env" <<EOF
TUNNEL_TOKEN=$TUNNEL_TOKEN
EOF
elif ((${#tunnel_updates[@]})); then
    set_keys "$etc/cloudflared.env" TUNNEL_TOKEN
fi
unset IAM_SMTP_PASSWORD TUNNEL_TOKEN

# --- Fichiers du dépôt -----------------------------------------------------
install -d -m 0755 "$etc/initdb" "$units" "$systemd_dir" "$sbin"
install -m 0644 "$src/scripts/roles.sql" "$src/scripts/database.psql" "$etc/initdb/"
install -m 0644 "$src/deploy/pg_hba.conf" "$etc/pg_hba.conf"
install -m 0644 "$src/deploy/quadlet/"* "$units/"
if ((tunnel)); then
    install -m 0644 "$src/deploy/Caddyfile.tunnel" "$etc/Caddyfile.tunnel"
    install -m 0644 "$src/deploy/quadlet-tunnel/"* "$units/"
else
    install -m 0644 "$src/deploy/Caddyfile" "$etc/Caddyfile"
    # Retour du tunnel vers Caddy exposé : l'unité cloudflared n'a plus lieu d'être.
    if [[ -e $units/studysen-cloudflared.container ]]; then
        systemctl stop studysen-cloudflared.service || true
        rm -f -- "$units/studysen-cloudflared.container"
    fi
fi
install_script "$src/deploy/deploy.sh" studysen-deploy
install_script "$src/deploy/backup.sh" studysen-backup
install_script "$src/deploy/restore-check.sh" studysen-restore-check
install -m 0644 "$src/deploy/systemd/"studysen-* "$systemd_dir/"
QUADLET_UNIT_DIRS=$units "$quadlet" -dryrun > /dev/null || die "unités Quadlet invalides"
systemctl daemon-reload
systemctl enable --now studysen-backup.timer studysen-restore-check.timer
log "fichiers installés"

((deploy)) || exit 0
# studysen-deploy télécharge, migre, démarre ou redémarre, vérifie la santé
# et revient en arrière si besoin, au premier passage comme aux suivants.
"$sbin/studysen-deploy" "$version" < /dev/null

cat <<EOF

Étapes restantes :
  - vérifier depuis Internet : curl -s -o /dev/null -w '%{http_code}\n' https://<nom public>/v1/me  (attendu : 401)
  - premier campus et administrateur APPEN : docs/deploiement.md, section « Premier campus et administrateur APPEN »
  - copie des sauvegardes hors serveur (restic) et pipeline GitHub : docs/deploiement.md
EOF
if ((tunnel)); then
    echo "  - fermer les ports 80 et 443 au pare-feu : le trafic arrive par le tunnel"
fi
