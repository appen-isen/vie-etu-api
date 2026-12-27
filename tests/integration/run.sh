#!/usr/bin/env bash
# Ne jamais réutiliser une URL, un volume ou un projet Compose du développeur.
set -Eeuo pipefail
umask 077
root=$PWD
export PODMAN_COMPOSE_WARNING_LOGS=false
unset IAM_EMAIL MAILPIT_SMTP_PORT MAILPIT_HTTP_PORT IAM_OTP_TTL IAM_LINK_TTL IAM_RESEND_AFTER IAM_DOMAINS IAM_OTP_KEY IAM_EMAIL_KEY
unset APP_ENV DATABASE_URL HTTP_PORT POSTGRES_PASSWORD MIGRATOR_PASSWORD API_PASSWORD POSTGRES_PORT
project="studysen-it-$(openssl rand -hex 8)"
work=$(mktemp -d)
compose=(bash "$root/scripts/compose.sh" -p "$project" --profile mail)
pid=
started=false
cleanup() {
    if [[ -n "$pid" ]]; then
        kill -TERM "$pid" 2>/dev/null || true
        wait "$pid" || true
    fi
    if "$started"; then
        "${compose[@]}" down -v --timeout 5
    fi
    rm -rf -- "$work"
}
trap cleanup EXIT
trap 'echo "Échec de l’intégration à la ligne $LINENO" >&2' ERR
trap 'exit 1' INT TERM

go build -race -cover -coverpkg=./... -o "$work/api" ./cmd/api
cd "$work"
mkdir scripts coverage
cp "$root/scripts/roles.sql" "$root/scripts/database.psql" scripts/
# Les scripts SQL publics sont lus par l'utilisateur postgres dans le conteneur.
chmod 644 scripts/roles.sql scripts/database.psql
cp "$root/docker-compose.yml" "$root/Makefile" .
cp "$root/scripts/seed.sql" "$root/scripts/purge.sql" "$root/scripts/compose.sh" scripts/
cp -R "$root/migrations" .
bash "$root/scripts/dev-init.sh"
if bash "$root/scripts/dev-init.sh" 2>/dev/null; then
    echo "La configuration locale a été écrasée" >&2
    exit 1
fi
printf 'MAILPIT_SMTP_PORT=0\nMAILPIT_HTTP_PORT=0\n' >> .env

# Vérifier les valeurs résolues sans jamais écrire le rendu Compose dans le journal.
sed -i 's/^POSTGRES_PORT=.*/POSTGRES_PORT=0/' .env
POSTGRES_PORT=15433 POSTGRES_PASSWORD=other MIGRATOR_PASSWORD=other API_PASSWORD=other \
    "${compose[@]}" --profile admin config --format json | python3 -I -c '
import json, sys
from pathlib import Path
expected = dict(line.split("=", 1) for line in Path(".env").read_text().splitlines()
    if "=" in line and not line.startswith("#"))
services = json.load(sys.stdin)["services"]
db = services["db"]
adminer = services["adminer"]
assert all(p["host_ip"]=="127.0.0.1" and str(p["published"])=="0" for p in services["mailpit"]["ports"])
assert adminer["environment"] == {"ADMINER_DEFAULT_SERVER": "db"}
assert adminer["ports"][0]["host_ip"] == "127.0.0.1"
assert str(adminer["ports"][0]["published"]) == "18081"
mode, command = db["healthcheck"]["test"]
assert mode == "CMD-SHELL"
for key in ("POSTGRES_PASSWORD", "MIGRATOR_PASSWORD", "API_PASSWORD"):
    assert db["environment"][key] == expected[key], key
    assert expected[key] not in command
assert str(db["ports"][0]["published"]) == expected["POSTGRES_PORT"]
Path("healthcheck.sh").write_text(command.replace("$$", "$") + "\n")
'
"${compose[@]}" config --quiet
started=true
if ! "${compose[@]}" up -d --wait --wait-timeout 60 db mailpit; then
    "${compose[@]}" logs db | grep -Ei 'permission denied|no such file|could not open|initdb: error' >&2 || true
    exit 1
fi
# Une simple vérification du port réussirait même avec un mot de passe périmé.
if "${compose[@]}" exec -T -e API_PASSWORD=invalid db sh -s < healthcheck.sh >denied.log 2>&1; then
    echo "La sonde accepte un mot de passe invalide" >&2
    exit 1
fi
grep -q 'password authentication failed for user "studysen_api"' denied.log
addr=$("${compose[@]}" port db 5432)
[[ "$addr" =~ ^127\.0\.0\.1:([1-9][0-9]*)$ ]] || { echo "Publication PostgreSQL non locale" >&2; exit 1; }
port=${BASH_REMATCH[1]}
mailport() {
    local addr
    addr=$("${compose[@]}" port mailpit "$1")
    [[ "$addr" =~ ^127\.0\.0\.1:([1-9][0-9]*)$ ]] || exit 1
    echo "${BASH_REMATCH[1]}"
}
export MAILPIT_SMTP_PORT MAILPIT_HTTP_PORT IAM_EMAIL=mailpit
MAILPIT_SMTP_PORT=$(mailport 1025)
MAILPIT_HTTP_PORT=$(mailport 8025)
curl --noproxy '*' -fsS --retry 10 --retry-connrefused "http://127.0.0.1:$MAILPIT_HTTP_PORT/api/v1/messages" >/dev/null
sed -i -e "s/^POSTGRES_PORT=.*/POSTGRES_PORT=$port/" -e "s/127.0.0.1:15432/127.0.0.1:$port/" .env

sql() {
    "${compose[@]}" exec -T db psql -X -v ON_ERROR_STOP=1 -Atq -U postgres -d studysen -c "$1"
}
migrate() {
    env -i PATH="$PATH" GOOSE_DRIVER=postgres goose -env=.env -dir=migrations "$@"
}

# Toujours exercer une montée de version, même avec la seule migration initiale.
# Seule la copie jetable des migrations contient cette table de recette.
cat > migrations/99998_fixture.sql <<'SQL'
-- +goose Up
CREATE TABLE studysen.fixture (id int PRIMARY KEY);
GRANT SELECT ON studysen.fixture TO studysen_api;
INSERT INTO studysen.fixture VALUES (42);

-- +goose Down
DROP TABLE studysen.fixture;
SQL

echo "Vérification des migrations et des droits"
export APP_ENV=dev GOCOVERDIR="$work/coverage"
expect_startup_failure() {
    if timeout 8 ./api >>startup.log 2>&1; then
        echo "Configuration de base incorrecte acceptée" >&2
        exit 1
    else
        [[ $? == 1 ]]
    fi
    tail -1 startup.log | grep -q "$1"
}
expect_startup_failure 'schéma ou privilèges'
migrate up-to 1
[[ $(sql "SELECT to_regnamespace('studysen') IS NOT NULL AND to_regclass('studysen.fixture') IS NULL") == t ]]
migrate down
[[ $(sql "SELECT to_regnamespace('studysen') IS NULL") == t ]]
migrate up-to 1
expect_startup_failure 'schéma ou privilèges'
migrate up-to 2
sql "INSERT INTO studysen.campuses (name) VALUES ('Recette')"
if migrate down >denied.log 2>&1; then
    echo "Retour destructif sur une base peuplée" >&2
    exit 1
fi
grep -q 'Retour destructif interdit' denied.log
[[ $(sql "SELECT count(*) FROM studysen.campuses WHERE name='Recette'") == 1 ]]
sql "DELETE FROM studysen.campuses WHERE name='Recette'"
migrate down
[[ $(sql "SELECT to_regclass('studysen.users') IS NULL") == t ]]
migrate up-to 2
expect_startup_failure 'schéma ou privilèges'
legacy=$(sql "INSERT INTO studysen.users(email_verified_at) VALUES (now()) RETURNING id")
migrate up-to 3
[[ $(sql "SELECT email_hmac IS NULL AND email_key_version IS NULL FROM studysen.users WHERE id='$legacy'") == t ]]
sql "INSERT INTO studysen.auth_rate_limits VALUES ('send.ip',sha256('fixture'),now(),1)"
if migrate down >denied.log 2>&1; then
    echo "Retour destructif après activation IAM" >&2
    exit 1
fi
grep -q 'Retour interdit après activation' denied.log
sql "DELETE FROM studysen.auth_rate_limits WHERE subject=sha256('fixture')"
migrate down
[[ $(sql "SELECT count(*) FROM studysen.users WHERE id='$legacy'") == 1 ]]
sql "DELETE FROM studysen.users WHERE id='$legacy'"
[[ $(sql "SELECT to_regclass('studysen.auth_challenges') IS NULL AND NOT has_column_privilege('studysen_api','studysen.users','email_verified_at','INSERT')") == t ]]
migrate up
migrate up
version_query="SELECT string_agg(version_id::text, ',' ORDER BY version_id)
    FROM public.goose_db_version WHERE is_applied AND version_id > 0"
versions=$(sql "$version_query")
expected=$(printf '%s\n' migrations/*.sql | awk -F'[/_]' '{print $2 + 0}' | sort -n | paste -sd, -)
[[ "$versions" == "$expected" ]]
sql "ALTER ROLE studysen_api CREATEDB"
expect_startup_failure 'schéma ou privilèges'
sql "ALTER ROLE studysen_api NOCREATEDB"
sql "GRANT UPDATE ON studysen.student_identities TO studysen_api"
expect_startup_failure 'schéma ou privilèges'
sql "REVOKE UPDATE ON studysen.student_identities FROM studysen_api"
for event in "id,id,'affiliation.approved'" "id,gen_random_uuid(),'profile.updated'"; do
    if sql "SET ROLE studysen_api; INSERT INTO studysen.security_audit_events(actor_id,user_id,action,request_id)
            SELECT $event,gen_random_uuid() FROM (SELECT gen_random_uuid() AS id) AS actor" >denied.log 2>&1; then
        echo "Écriture interdite dans le journal acceptée pour $event" >&2
        exit 1
    fi
    grep -q 'row-level security' denied.log
done
[[ $(sql "SELECT has_schema_privilege('studysen_api','studysen','USAGE') AND NOT has_schema_privilege('studysen_api','public','USAGE')") == t ]]
[[ $(sql "SELECT count(*) FROM pg_roles WHERE rolname IN ('studysen_api','studysen_migrator') AND NOT (rolsuper OR rolcreaterole OR rolcreatedb OR rolbypassrls)") == 2 ]]
if sql 'SET ROLE studysen_api; CREATE TABLE studysen.forbidden (id int)' >denied.log 2>&1; then
    echo "DDL applicatif autorisé" >&2
    exit 1
fi
grep -q 'permission denied for schema studysen' denied.log

cat > migrations/99999_failure.sql <<'SQL'
-- +goose Up
CREATE TABLE studysen.partial (id integer);
SELECT 1 / 0;
SQL
if migrate up >failure.log 2>&1; then
    echo "Migration invalide acceptée" >&2
    exit 1
fi
grep -q 'division by zero' failure.log
[[ $(sql "SELECT to_regclass('studysen.partial') IS NULL AND NOT EXISTS (SELECT FROM goose_db_version WHERE version_id=99999)") == t ]]

echo "Vérification de la restauration et des données fictives"
sql 'CREATE DATABASE studysen_restore'
"${compose[@]}" exec -T db psql -X -1 -U postgres -d studysen_restore -f - < scripts/database.psql
"${compose[@]}" exec -T db pg_dump -U postgres -Fc studysen > backup.dump
"${compose[@]}" exec -T db pg_restore -U postgres --single-transaction --exit-on-error -d studysen_restore < backup.dump

# Une connexion TCP réelle applique les paramètres du rôle dans la base cible.
restored_sql() {
    "${compose[@]}" exec -T db sh -ec '
        case "$1" in
            studysen_api) export PGPASSWORD="$API_PASSWORD" ;;
            studysen_migrator) export PGPASSWORD="$MIGRATOR_PASSWORD" ;;
            *) exit 1 ;;
        esac
        exec psql -XAtqw -v ON_ERROR_STOP=1 -h db -U "$1" -d studysen_restore -c "$2"
    ' sh "$1" "$2"
}
[[ $(restored_sql studysen_api "SELECT current_schema()") == studysen ]]
[[ $(restored_sql studysen_api "SELECT id FROM fixture") == 42 ]]
[[ $(restored_sql studysen_api "SELECT NOT has_database_privilege(current_database(), 'CREATE')
    AND NOT has_database_privilege(current_database(), 'TEMP')
    AND NOT has_database_privilege('pg_monitor', current_database(), 'CONNECT')
    AND NOT has_schema_privilege('public', 'USAGE')") == t ]]
if restored_sql studysen_api 'CREATE TABLE studysen.forbidden (id int)' >denied.log 2>&1; then
    echo "DDL applicatif autorisé après restauration" >&2
    exit 1
fi
grep -q 'permission denied for schema studysen' denied.log
[[ $(restored_sql studysen_migrator "$version_query") == "$versions" ]]
restored_sql studysen_migrator 'BEGIN; CREATE SCHEMA migration_probe; CREATE TABLE studysen.probe (id int); ROLLBACK'

echo "Vérification du serveur, de la panne et de la reprise"
# Un port ouvert sans réponse PostgreSQL doit respecter le budget initial.
python3 -I - <<'PY'
import os
import socket
import subprocess
import time

with socket.socket() as stalled, open('startup.log', 'ab') as log:
    stalled.bind(('127.0.0.1', 0))
    stalled.listen()
    port = stalled.getsockname()[1]
    dsn = f'postgres://user:secret-canary@127.0.0.1:{port}/db?sslmode=disable'
    start = time.monotonic()
    result = subprocess.run(['./api'], env=dict(os.environ, DATABASE_URL=dsn),
                            stdout=log, stderr=log, timeout=8)
    assert result.returncode == 1 and 4.9 <= time.monotonic() - start < 7
PY
tail -1 startup.log | grep -q 'context deadline exceeded'
export HTTP_PORT
HTTP_PORT=$(python3 -I -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1])')
url="http://127.0.0.1:$HTTP_PORT"
probe() {
    curl --noproxy '*' -s --max-time 4 -o body -w '%{http_code}' "$url/$1"
}
for signal in TERM INT; do
    ./api >>api.log 2>&1 &
    pid=$!
    for _ in {1..100}; do
        kill -0 "$pid"
        if [[ $(probe live) == 200 ]]; then break; fi
        sleep 0.1
    done
    [[ $(probe health) == 200 ]]
    grep -q '"status":"ok"' body
    [[ $(probe swagger/doc.json) == 200 ]]
    cmp "$root/api/openapi.json" body
    if [[ "$signal" == TERM ]]; then
        echo "Vérification de l'onboarding et des profils sur le serveur HTTP"
        (cd "$root" && env -u GOCOVERDIR STUDYSEN_TEST_DIR="$work" go test -count=1 -race -tags=integration ./tests/integration)
        echo "Vérification de la panne SMTP et de la purge"
        "${compose[@]}" stop mailpit
        status=$(curl --noproxy '*' -sS --max-time 9 -o body -w '%{http_code}' -H 'Content-Type: application/json' \
            --data '{"email":"panne@campus.example.test","context_hash":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"}' \
            "$url/v1/auth/email/challenges")
        [[ "$status" == 503 ]]
        grep -q '"code":"unavailable"' body
        [[ $(sql "SELECT count(*) FROM studysen.auth_challenges c JOIN studysen.security_audit_events a
            ON c.id=a.challenge_id WHERE a.action='email.failed' AND c.invalidated_at IS NOT NULL AND c.delivered_at IS NULL AND c.context_hash=decode(repeat('00',32),'hex')") == 1 ]]
        sql "UPDATE studysen.auth_challenges SET issued_at=issued_at-interval '2 days', expires_at=expires_at-interval '2 days'
            WHERE id=(SELECT id FROM studysen.auth_challenges WHERE purpose='continuation' LIMIT 1)"
        [[ $(sql "SELECT count(*)>0 FROM studysen.auth_challenges WHERE expires_at<now()-interval '1 day'") == t ]]
        make COMPOSE="bash scripts/compose.sh -p $project" seed purge
        make COMPOSE="bash scripts/compose.sh -p $project" seed
        [[ $(sql "SELECT count(*) FROM studysen.promotions p JOIN studysen.campuses c ON c.id=p.campus_id
            WHERE c.name='Campus fictif' AND p.name='Promotion fictive'") == 1 ]]
        [[ $(sql "SELECT count(*) FROM studysen.auth_challenges WHERE expires_at<now()-interval '1 day'") == 0 ]]
        [[ $(sql "SELECT count(*)>0 FROM studysen.auth_challenges WHERE expires_at>now()") == t ]]
        expect_startup_failure 'listen tcp'
        sql "ALTER ROLE studysen_api NOLOGIN"
        sql "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE usename='studysen_api'" >/dev/null
        [[ $(probe live) == 200 && $(probe health) == 503 ]]
        grep -q '"status":"db_unreachable"' body
        sql "ALTER ROLE studysen_api LOGIN"
        [[ $(probe health) == 200 ]]
    fi
    kill -s "$signal" "$pid"
    wait "$pid"
    pid=
done
python3 -I - <<'PY'
import json
from pathlib import Path
logs = Path('api.log').read_text() + Path('startup.log').read_text()
# Les lignes commentées du modèle (# IAM_SMTP_PASSWORD=) ne sont pas des secrets.
secrets = [value for line in Path('.env').read_text().splitlines()
    if not line.startswith('#') and ('PASSWORD=' in line or 'KEY=' in line)
    for value in [line.split('=', 1)[1]] if value]
assert all(token not in logs for token in [*secrets, 'secret-canary', 'postgres://', 'CanariProfil', 'CanariBio', 'Bearer ', 'DEMo', 'example.test', 'link_token', 'context_secret', 'continuation_token'])
entries = [json.loads(line) for line in logs.splitlines()]
assert sum(entry['msg'] == 'API arrêtée' for entry in entries) == 2
assert all(entry['time'].endswith('Z') for entry in entries)
assert any(entry.get('status') == 503 and entry['route'] == 'GET /health' for entry in entries)
PY
go tool covdata percent -i=coverage
go tool covdata textfmt -i=coverage -o="$root/coverage.integration.out"
echo "Intégration PostgreSQL réussie"
