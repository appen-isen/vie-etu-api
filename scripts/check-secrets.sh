#!/usr/bin/env bash
set -euo pipefail

# .gitignore ne protège ni les ajouts forcés ni les fichiers déjà suivis.
forbidden=$(git ls-files --cached -- ':(glob)**/.env' ':(glob)**/.env.*' ':(exclude,top).env.example')
if [[ -n "$forbidden" ]]; then
    echo "Fichier d’environnement interdit dans l’index Git" >&2
    exit 1
fi

gitleaks git --redact=100 --log-opts="--all" .
gitleaks git --redact=100 --pre-commit --staged .
gitleaks git --redact=100 --pre-commit .

# Les fichiers non suivis n’apparaissent dans aucun diff. Ne pas suivre de lien
# vers un fichier externe, ni lire les secrets locaux exclus par Git.
git ls-files --others --exclude-standard -z | while IFS= read -r -d '' file; do
    if [[ -f "$file" && ! -L "$file" ]]; then
        gitleaks dir --no-banner --redact=100 --log-level warn -- "$file"
    fi
done
