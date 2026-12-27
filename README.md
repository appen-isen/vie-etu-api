# Studysen API

[![Vérification API](https://github.com/appen-isen/vie-etu-api/actions/workflows/ci.yml/badge.svg)](https://github.com/appen-isen/vie-etu-api/actions/workflows/ci.yml)
[![Go](https://img.shields.io/badge/Go-1.27-00ADD8?logo=go&logoColor=white)](go.mod)
[![Licence](https://img.shields.io/badge/licence-Apache%202.0-blue)](LICENSE)

API de la plateforme de vie étudiante Studysen, portée par le club APPEN de l'ISEN Ouest. Elle sert l'application mobile : clubs, adhésions, missions et validation des heures d'engagement, avec une authentification indépendante de WebAurion.

> Projet en phase de MVP de démonstration, avec données fictives uniquement. Ce n'est pas un service de production homologué.

## Fonctionnalités

- **Connexion sans mot de passe** : code ou lien par courriel, puis session mobile à jetons opaques renouvelables ([sessions](docs/sessions.md)).
- **Profils étudiants** : annuaire filtré par campus, avec paramètres de visibilité ([profils](docs/profils.md)).
- **Clubs et BDE** : annuaire, demandes d'adhésion, fiche et bureau gérés par le président, mandats à échéance ([clubs](docs/clubs.md)).
- **Réseau social** : publications individuelles, de club, de promotion et intercampus, commentaires, réactions et modération par campus ou promotion ([social](docs/social.md)).
- **Heures d'engagement** : missions, déclaration, prévalidation par le club, approbation par l'administration scolaire et registre des crédits auditable ([heures](docs/heures.md)).
- **Rôles contextualisés** : permissions granulaires par club, mandat global APPEN unique et transférable, intégration des clubs et gestion des campus ([rôles](docs/roles.md)).
- **Contrat OpenAPI 3.1** ([`api/openapi.json`](api/openapi.json)), servi par Swagger UI en développement.

## Prérequis

- Linux, Git, Make, OpenSSL
- [Go 1.27.5](https://go.dev/dl/) avec un compilateur C
- [Podman](https://podman.io/) avec un fournisseur Compose

## Quick Start

```bash
git clone https://github.com/appen-isen/vie-etu-api.git && cd vie-etu-api
make tools   # outils épinglés dans .tools/bin
make run     # .env, PostgreSQL, migrations, Mailpit et API
```

L'API écoute sur <http://127.0.0.1:8080>. La documentation interactive est sur [`/swagger/index.html`](http://127.0.0.1:8080/swagger/index.html), et les courriels de connexion sont visibles dans Mailpit sur <http://127.0.0.1:18025>.

```bash
curl http://127.0.0.1:8080/health   # {"environnement":"developpement","status":"ok"}
```

Les autres commandes, la configuration et la restauration sont décrites dans le [guide de développement](docs/developpement.md).

## Architecture

Monolithe modulaire en Go (`net/http`) sur PostgreSQL. Chaque module reçoit la transaction de l'appelant ; les droits sont vérifiés côté serveur, dans la base.

```text
cmd/api/              point d'entrée
internal/httpapi/     transport HTTP, contrat d'erreurs
internal/identity/    preuves e-mail et sessions
internal/profiles/    profils et annuaire
internal/clubs/       clubs et équipes
internal/memberships/ demandes d'adhésion
internal/missions/    missions des clubs
internal/hours/       déclarations, revues et registre
internal/platform/    administration globale APPEN
internal/social/      publications, interactions, modération
migrations/           migrations Goose versionnées
api/                  contrat OpenAPI
deploy/               Quadlet, Caddy et modèles de configuration
```

Les décisions d'architecture sont dans [`docs/adr/`](docs/adr/), l'analyse des menaces dans [`docs/security/`](docs/security/menaces.md) et la mise en production dans [`docs/deploiement.md`](docs/deploiement.md).

## Tests

```bash
make test              # tests unitaires et de contrat, sans base
make check             # format, lint, code mort, couverture, sécurité, race
make test-integration  # PostgreSQL et Mailpit éphémères, parcours HTTP complets
```

## Contribution

Consulter [CONTRIBUTING.md](CONTRIBUTING.md).

## Licence

Distribué sous licence [Apache 2.0](LICENSE).
