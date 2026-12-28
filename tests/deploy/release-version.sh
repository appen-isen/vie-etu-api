#!/usr/bin/env bash
# Teste scripts/release-version.sh sur un dépôt Git jetable : fichiers
# déterminants ou non, types de commits, première version, versions 0.x et 1.x.
set -Eeuo pipefail
root=$(cd "$(dirname "$0")/../.." && pwd)
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT

export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null
git -C "$work" init -q -b master
git -C "$work" config user.name test
git -C "$work" config user.email test@example.org
git -C "$work" config commit.gpgsign false
git -C "$work" config tag.gpgsign false

# change FICHIER "message" [corps] : modifie un fichier et le commite.
change() {
    mkdir -p "$work/$(dirname "$1")"
    echo "$RANDOM$RANDOM" >> "$work/$1"
    git -C "$work" add -- "$1"
    if [[ -n ${3:-} ]]; then
        git -C "$work" commit -q -m "$2" -m "$3"
    else
        git -C "$work" commit -q -m "$2"
    fi
}
next() { (cd "$work" && bash "$root/scripts/release-version.sh" HEAD 2> "$work/.err"); }
expect() {
    local got
    got=$(next | sed -n 's/^version=//p')
    [[ $got == "$1" ]] || { echo "échec : $2 (attendu « $1 », obtenu « $got »)" >&2; cat "$work/.err" >&2; exit 1; }
}
tag() { git -C "$work" tag -a "$1" -m "$1"; }

change README.md "docs: présenter le projet"
change docs/guide.md "feat: guide"
expect "" "documentation seule publiée"

change internal/clubs/clubs.go "fix(clubs): corriger l'annuaire"
expect v0.1.0 "première version"
[[ $(next | sed -n 's/^previous=//p') == "" ]] || { echo "échec : version précédente inventée" >&2; exit 1; }
tag v0.1.0

change tests/integration/x_test.go "feat: nouveau test"
change internal/clubs/clubs_test.go "feat: test unitaire"
change .github/workflows/ci.yml "ci: ajuster"
change deploy/env.example "feat: exemple"
expect "" "tests, workflows ou modèle d'environnement publiés"
change deploy/dev/install.sh "feat(deploy): instance de développement"
expect "" "instance de développement publiée en production"

change internal/hours/hours.go "refactor(hours): simplifier"
expect v0.1.1 "correctif"
change migrations/00011_x.sql "feat(db): ajouter une table"
expect v0.2.0 "fonctionnalité"
change go.mod "fix: mettre à jour pgx"
expect v0.2.0 "un correctif ne réduit pas une fonctionnalité"
change cmd/api/main.go "feat(api)!: changer le contrat"
expect v0.2.0 "rupture en 0.x"
[[ $(next | sed -n 's/^bump=//p') == major ]] || { echo "échec : rupture non détectée" >&2; exit 1; }
[[ $(next | sed -n 's/^previous=//p') == v0.1.0 ]] || { echo "échec : version précédente" >&2; exit 1; }
tag v0.2.0

change deploy/install.sh "fix(deploy): corriger l'installation"
expect v0.2.1 "fichier de déploiement"
tag v0.2.1
change scripts/roles.sql "chore: rôles" "BREAKING CHANGE: rôles renommés"
expect v0.3.0 "rupture dans le corps en 0.x"
tag v1.4.2
change Containerfile "fix: image"
expect v1.4.3 "correctif en 1.x"
change api/openapi.json "feat(api)!: supprimer une route"
expect v2.0.0 "rupture en 1.x"

# Un pied Release-As impose une version plus élevée, jamais plus basse.
change internal/x.go "feat: stabiliser" "Release-As: v3.0.0"
change internal/x.go "fix(api)!: rupture après le pied"
expect v3.0.0 "Release-As avec une rupture plus récente"
git -C "$work" tag v3.0.0
change internal/x.go "fix: petit" "Release-As: v2.9.0"
status=0; next > /dev/null || status=$?
[[ $status == 2 ]] || { echo "échec : Release-As inférieur accepté" >&2; exit 1; }
git -C "$work" reset -q --hard HEAD~1

# Une version déjà prise (ici par un tag posé ailleurs) n'est jamais réutilisée.
change internal/y.go "fix: suite"
git -C "$work" tag v3.0.1 v0.1.0
status=0; next > /dev/null || status=$?
[[ $status == 1 ]] || { echo "échec : tag existant accepté" >&2; exit 1; }

status=0; (cd "$work" && bash "$root/scripts/release-version.sh" inconnu 2> /dev/null) || status=$?
[[ $status == 2 ]] || { echo "échec : commit inconnu accepté" >&2; exit 1; }

echo "Versions : 17 scénarios réussis"
