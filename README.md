# Studysen API

[![Vérification API](https://github.com/appen-isen/vie-etu-api/actions/workflows/ci.yml/badge.svg)](https://github.com/appen-isen/vie-etu-api/actions/workflows/ci.yml)
[![Go](https://img.shields.io/badge/Go-1.27-00ADD8?logo=go&logoColor=white)](go.mod)
[![Licence](https://img.shields.io/badge/licence-Apache%202.0-blue)](LICENSE)

API de la plateforme de vie étudiante Studysen, portée par le club APPEN de l'ISEN Ouest. Elle sert l'application mobile : clubs, adhésions, réseau social et validation des heures d'engagement, avec une connexion indépendante de WebAurion.

## Fonctionnalités

| Domaine | En bref | Détails |
| --- | --- | --- |
| Connexion et sessions | Code ou lien par courriel, session mobile renouvelable | [sessions](docs/sessions.md), [courriel](docs/iam-email.md) |
| Profils | Annuaire par campus, visibilité réglable | [profils](docs/profils.md) |
| Clubs et BDE | Annuaire, adhésions, fiche et équipe gérées par le président | [clubs](docs/clubs.md) |
| Réseau social | Publications, commentaires, réactions, modération | [social](docs/social.md) |
| Heures d'engagement | Missions, déclaration, prévalidation, approbation, registre | [heures](docs/heures.md) |
| Rôles | Permissions par club, campus et promotion ; administrateur APPEN unique | [rôles](docs/roles.md) |

Le contrat est décrit en OpenAPI 3.1 dans [`api/openapi.json`](api/openapi.json) ; le client mobile en est généré ([docs/mobile.md](docs/mobile.md)).

## Quick Start

Prérequis : Linux, Git, Make, OpenSSL, [Go 1.27.5](https://go.dev/dl/) avec un compilateur C, [Podman](https://podman.io/) avec un fournisseur Compose.

```bash
git clone https://github.com/appen-isen/vie-etu-api.git && cd vie-etu-api
make tools   # outils épinglés dans .tools/bin
make run     # .env, PostgreSQL, migrations, Mailpit et API
```

- API : <http://127.0.0.1:8080> (`curl http://127.0.0.1:8080/health`)
- Swagger : <http://127.0.0.1:8080/swagger/index.html>
- Courriels de connexion (Mailpit) : <http://127.0.0.1:18025>

Suite : [guide de développement](docs/developpement.md).

## Mise en production en bref

Un seul serveur Linux avec Podman, PostgreSQL sans réseau et Caddy (HTTPS automatique), uniquement des composants libres et gratuits.

- **Avec la pipeline (recommandé)** : saisir la configuration dans l'environnement GitHub `production`, préparer le serveur une fois avec `./deploy/install.sh --ci-key '<clé publique>'`, puis fusionner sur `master` : la pipeline ignore les changements sans effet sur la production (documentation, tests), calcule la version depuis les Conventional Commits, crée le tag et déploie après approbation.
- **À la main** : `./deploy/install.sh v0.1.0` depuis un clone du dépôt sur le serveur ; le script pose six questions et génère tous les secrets.

Installation pas à pas : [guide de mise en production](docs/deploiement.md). Mises à jour, retour arrière, sauvegardes et pannes : [exploitation](docs/exploitation.md).

## Architecture

Monolithe modulaire en Go (`net/http`) sur PostgreSQL. Les droits sont vérifiés côté serveur, à chaque requête.

```text
cmd/api/     point d'entrée
internal/    modules : identity, profiles, clubs, memberships, missions, hours, platform, social, httpapi
migrations/  migrations Goose versionnées
api/         contrat OpenAPI
deploy/      installation, Quadlet, Caddy, sauvegardes, déploiement
```

## Documentation

| Sujet | Document |
| --- | --- |
| Développement local, configuration, restauration | [docs/developpement.md](docs/developpement.md) |
| Brancher l'application mobile (client généré) | [docs/mobile.md](docs/mobile.md) |
| Mise en production | [docs/deploiement.md](docs/deploiement.md) |
| Exploitation : versions, retour arrière, sauvegardes, pannes | [docs/exploitation.md](docs/exploitation.md) |
| Rôles et permissions | [docs/roles.md](docs/roles.md) |
| Décisions d'architecture | [docs/adr/](docs/adr/) |
| Analyse des menaces | [docs/security/menaces.md](docs/security/menaces.md) |

## Tests

```bash
make test              # unitaires et contrat, sans base
make test-integration  # PostgreSQL et Mailpit éphémères, parcours HTTP complets
make check             # format, lint, code mort, scripts serveur, couverture, sécurité, -race
```

## Contribution

Consulter [CONTRIBUTING.md](CONTRIBUTING.md).

## Licence

Distribué sous licence [Apache 2.0](LICENSE).

## Mainteneurs

<a href="https://github.com/sony-level"><img src="https://github.com/sony-level.png?size=96" width="48" height="48" alt="sony-level"></a>
