#!/usr/bin/env bash
# Calcule la version à publier pour un commit de master, d'après les
# Conventional Commits écrits depuis le dernier tag vX.Y.Z qui en est
# l'ancêtre. Utilisé par .github/workflows/release.yml.
#
#   scripts/release-version.sh <commit>
#
# Seuls comptent les commits qui modifient un fichier déterminant pour la
# production : le code et le contrat embarqués dans l'API, les migrations,
# les dépendances, les images et les fichiers de déploiement (hors instance
# de développement, deploy/dev). Documentation, tests et workflows ne
# déclenchent aucune mise en production ; le script
# n'écrit alors rien et réussit.
#
# Sortie, au format de GITHUB_OUTPUT : version=vX.Y.Z, bump=major|minor|patch|forced,
# previous=<dernier tag ou vide>.
#   - « type!: » ou « BREAKING CHANGE: » : majeure (mineure tant que la version est 0.x) ;
#   - « feat: » : mineure ;
#   - tout autre commit déterminant : correctif.
# Premier tag : v0.1.0. Un pied de commit « Release-As: vX.Y.Z » impose un
# numéro plus élevé que le calcul (passage à v1.0.0, par exemple).
set -Eeuo pipefail

sha=${1:-}
[[ -n $sha ]] || { echo "usage : release-version.sh <commit>" >&2; exit 2; }
git rev-parse -q --verify "$sha^{commit}" > /dev/null || { echo "commit inconnu : $sha" >&2; exit 2; }

paths=(cmd internal migrations api go.mod go.sum Containerfile .containerignore deploy
    scripts/roles.sql scripts/database.psql
    ':(exclude,glob)**/*_test.go' ':(exclude)deploy/env.example' ':(exclude)deploy/dev')

previous=$(git describe --tags --abbrev=0 --match 'v[0-9]*' "$sha" 2> /dev/null || true)
if [[ -n $previous && ! $previous =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
    echo "dernier tag invalide : $previous" >&2
    exit 2
fi
range=$sha
[[ -z $previous ]] || range=$previous..$sha

mapfile -t commits < <(git rev-list --no-merges "$range" -- "${paths[@]}")
if ((${#commits[@]} == 0)); then
    echo "aucun fichier déterminant modifié depuis ${previous:-le début} : pas de mise en production" >&2
    exit 0
fi

bump='patch'
forced=''
for commit in "${commits[@]}"; do
    subject=$(git log -1 --format=%s "$commit")
    body=$(git log -1 --format=%b "$commit")
    if [[ $body =~ (^|$'\n')Release-As:\ *(v[0-9]+\.[0-9]+\.[0-9]+)[[:space:]]*($|$'\n') ]]; then
        forced=${BASH_REMATCH[2]}
    fi
    if [[ $subject =~ ^[a-z]+(\([^\)]*\))?!: || $body == *"BREAKING CHANGE:"* || $body == *"BREAKING-CHANGE:"* ]]; then
        bump=major
    elif [[ $bump != major && $subject =~ ^feat(\([^\)]*\))?: ]]; then
        bump=minor
    fi
done

if [[ -z $previous ]]; then
    version=v0.1.0
else
    IFS=. read -r major minor patch <<< "${previous#v}"
    case $bump in
        major)
            # Avant 1.0.0, une rupture incrémente la version mineure (SemVer §4).
            if ((major == 0)); then
                minor=$((minor + 1)) patch=0
            else
                major=$((major + 1)) minor=0 patch=0
            fi
            ;;
        minor) minor=$((minor + 1)) patch=0 ;;
        patch) patch=$((patch + 1)) ;;
    esac
    version=v$major.$minor.$patch
fi
# newer A B : A est strictement plus récente que B.
newer() { [[ $1 != "$2" && $(printf '%s\n%s\n' "${1#v}" "${2#v}" | sort -V | tail -n 1) == "${1#v}" ]]; }
if [[ -n $forced ]]; then
    if ! newer "$forced" "$version" && [[ $forced != "$version" ]]; then
        echo "Release-As: $forced n'est pas supérieure à la version calculée $version" >&2
        exit 2
    fi
    version=$forced bump=forced
fi
if git rev-parse -q --verify "refs/tags/$version" > /dev/null; then
    echo "le tag $version existe déjà" >&2
    exit 1
fi

echo "${#commits[@]} commit(s) déterminant(s) depuis ${previous:-le début}, $bump : $version" >&2
printf 'version=%s\nbump=%s\nprevious=%s\n' "$version" "$bump" "$previous"
