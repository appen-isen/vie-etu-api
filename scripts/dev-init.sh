#!/usr/bin/env bash
# Crée le fichier local .env une seule fois, sans écraser un environnement existant.
set -euo pipefail
set -C
umask 077
if [[ -e .env ]]; then
    echo "Configuration existante (.env). Voir la procédure de transition dans README.md." >&2
    exit 1
fi

admin=$(openssl rand -hex 24)
migrator=$(openssl rand -hex 24)
api=$(openssl rand -hex 24)
lookup=$(openssl rand -hex 32)
otp=$(openssl rand -hex 32)
port=15432
cat > .env <<EOF
# Configuration locale Studysen. Ne jamais versionner ni partager ce fichier.
# L'API n'utilise que API_PASSWORD ; les autres secrets servent à l'outillage local.
POSTGRES_PORT=$port
POSTGRES_PASSWORD=$admin
MIGRATOR_PASSWORD=$migrator
API_PASSWORD=$api
GOOSE_DBSTRING="postgres://studysen_migrator:$migrator@127.0.0.1:$port/studysen?sslmode=disable"
HTTP_PORT=8080
DATABASE_URL="postgres://studysen_api:\${API_PASSWORD}@127.0.0.1:\${POSTGRES_PORT}/studysen?sslmode=disable"
IAM_EMAIL_KEY=$lookup
IAM_OTP_KEY=$otp
IAM_DOMAINS=campus.example.test,info.example.test
# Mode smtp (IAM_EMAIL=smtp make run) : décommenter et adapter (page « IAM, preuve par
# courriel du pilote » de la documentation des mainteneurs).
# IAM_SMTP_HOST=smtp-relay.brevo.com
# IAM_SMTP_PORT=465
# IAM_SMTP_USER=
# IAM_SMTP_PASSWORD=
# IAM_SMTP_FROM=no-reply@studysen.fr
# IAM_LINK_ORIGIN=https://login.studysen.example.test
EOF
