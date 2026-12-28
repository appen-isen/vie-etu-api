#!/usr/bin/env bash
# Tester les ajouts forcés et les trois états locaux sans utiliser l’index du développeur.
set -euo pipefail
umask 077
root=$PWD
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
cd "$work"
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE
git init -q
cp "$root/.gitignore" .
touch .env .env.local .env.example
for file in .env .env.local; do
    git check-ignore -q "$file" || { echo "$file reste visible par Git" >&2; exit 1; }
done
git add .env.example

check_local() {
    bash "$root/scripts/check-secrets.sh" >"$work/.env.test-log" 2>&1
}
expect_rejection() {
    if check_local; then
        echo "Contrôle des secrets inopérant pour $1" >&2
        exit 1
    fi
    grep -Fq "$2" .env.test-log
}

check_local
git add -f .env
expect_rejection "un fichier local indexé de force" "Fichier d’environnement interdit"
git rm --cached -q .env

# Valeur synthétique déterministe pour ne pas dépendre de l'entropie d'un tirage.
fingerprint=$(printf 'studysen-secret-de-test' | sha256sum)
printf 'api_key="%s"\n' "${fingerprint%% *}" > canary.txt
expect_rejection "un fichier non suivi" "leaks found:"
git add canary.txt
: > canary.txt
expect_rejection "un secret présent seulement dans l’index" "leaks found:"
git add canary.txt
printf 'api_key="%s"\n' "${fingerprint%% *}" > canary.txt
expect_rejection "une modification non indexée" "leaks found:"
echo "Protection des fichiers locaux et de l’index vérifiée"
