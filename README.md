<div align="center">

# Studysen API

**L'API de la plateforme de vie étudiante Studysen** : clubs, adhésions, réseau social et validation des heures d'engagement.

[![CI](https://github.com/appen-isen/vie-etu-api/actions/workflows/ci.yml/badge.svg)](https://github.com/appen-isen/vie-etu-api/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/appen-isen/vie-etu-api?label=version)](https://github.com/appen-isen/vie-etu-api/releases)
[![Go](https://img.shields.io/badge/Go-1.27-00ADD8?logo=go&logoColor=white)](go.mod)
[![OpenAPI](https://img.shields.io/badge/OpenAPI-3.1-6BA539?logo=openapiinitiative&logoColor=white)](api/openapi.json)
[![Licence](https://img.shields.io/badge/licence-Apache%202.0-blue)](LICENSE)

</div>

Studysen est porté par [APPEN](https://github.com/appen-isen), le club d'informatique et d'open source de l'ISEN Ouest. Cette API sert l'[application mobile Studysen](https://github.com/appen-isen/studysen). Elle est indépendante de WebAurion : Studysen ne demande ni ne conserve jamais les identifiants ISEN ou Microsoft des étudiants.

> [!NOTE]
> Le projet est en phase de pilote, avec des données fictives. Les règles administratives (quotas d'heures, validation) sont des hypothèses en cours de validation avec l'établissement.

## Sommaire

- [Fonctionnalités](#fonctionnalités)
- [Démarrage rapide](#démarrage-rapide)
- [Utiliser l'API](#utiliser-lapi)
- [Architecture](#architecture)
- [Qualité et tests](#qualité-et-tests)
- [Déploiement](#déploiement)
- [Contribuer](#contribuer)
- [Sécurité](#sécurité)
- [Licence](#licence)

## Fonctionnalités

| Domaine | Ce que fait l'API |
| --- | --- |
| **Connexion sans mot de passe** | Code ou lien reçu par courriel, puis session mobile renouvelable et révocable appareil par appareil |
| **Profils** | Annuaire par campus, pseudonyme unique, visibilité du nom et de la promotion réglable par l'étudiant |
| **Clubs et BDE** | Annuaire, demandes d'adhésion, fiche et équipe gérées par le président, intégration de nouveaux clubs par APPEN |
| **Réseau social** | Publications d'un étudiant, d'un club ou d'une promotion, commentaires, réactions, signalements et modération |
| **Heures d'engagement** | Missions confiées par le club, déclaration, prévalidation, approbation par l'administration, registre en ajout seul |
| **Rôles** | Permissions limitées à un club, un campus ou une promotion, recalculées par le serveur à chaque requête |

Principes appliqués partout : **refus par défaut**, aucune validation de ses propres heures, journal des actions sensibles, et données d'un autre campus inaccessibles.

## Démarrage rapide

**Prérequis** : Linux, Git, Make, OpenSSL, [Go 1.27](https://go.dev/dl/) avec un compilateur C, et [Podman](https://podman.io/) avec un fournisseur Compose.

```bash
git clone https://github.com/appen-isen/vie-etu-api.git
cd vie-etu-api
make tools   # outils de développement épinglés, dans .tools/bin
make run     # PostgreSQL, migrations, Mailpit et API
make seed    # dans un autre terminal : campus, promotion et clubs fictifs
```

| Service | Adresse |
| --- | --- |
| API | http://127.0.0.1:8080 (`curl http://127.0.0.1:8080/health`) |
| Swagger UI | http://127.0.0.1:8080/swagger/index.html |
| Courriels de connexion (Mailpit) | http://127.0.0.1:18025 |

Pour se connecter en local, utiliser une adresse fictive comme `ana@campus.example.test`. Le code à six chiffres arrive dans Mailpit, aucun courriel ne part.

## Utiliser l'API

Le contrat de référence est [`api/openapi.json`](api/openapi.json), en OpenAPI 3.1. Il est écrit avant le code et vérifié contre le routeur réel à chaque PR.

| Environnement | URL | Usage |
| --- | --- | --- |
| Local | `http://127.0.0.1:8080` | Développement de l'API, Swagger disponible |
| Développement partagé | `https://api-dev.studysen.fr` (en cours de mise en place) | Développement de l'application, dernier commit de `develop`, données fictives |
| Production | `https://api.studysen.fr` | Application publiée dans les stores uniquement |

Toutes les routes métier exigent une session : sans jeton, l'API répond `401 {"code":"invalid_proof"}`.

**Générer un client typé.** Le client, ses types et ses règles de validation se génèrent depuis le contrat, par exemple en TypeScript avec [`@hey-api/openapi-ts`](https://heyapi.dev) :

```bash
npx @hey-api/openapi-ts \
  -i https://raw.githubusercontent.com/appen-isen/vie-etu-api/develop/api/openapi.json \
  -o src/api -p @hey-api/client-fetch zod @tanstack/react-query
```

## Architecture

Monolithe modulaire en Go (`net/http`) sur PostgreSQL 16. Chaque module porte ses règles métier ; les invariants critiques (crédit unique, séparation des revues) sont aussi garantis par la base.

```text
cmd/api/      point d'entrée
internal/     modules : identity, profiles, clubs, memberships, missions, hours, platform, social, httpapi
migrations/   migrations Goose versionnées, uniquement additives
api/          contrat OpenAPI
deploy/       installation serveur, unités Quadlet, Caddy, sauvegardes
tests/        tests de contrat, d'intégration et des scripts serveur
```

| Brique | Choix |
| --- | --- |
| Langage | Go 1.27, bibliothèque standard pour HTTP |
| Données | PostgreSQL 16 via pgx, migrations Goose, rôles séparés pour l'API et les migrations |
| Conteneurs | Podman et Quadlet (systemd), image distroless non root |
| Contrat | OpenAPI 3.1, validé dans les tests |

## Qualité et tests

```bash
make test              # tests unitaires et de contrat, sans base
make test-integration  # PostgreSQL et Mailpit éphémères, parcours HTTP complets
make check             # format, lint, code mort, scripts serveur, couverture, sécurité, -race
```

La CI bloque toute PR qui échoue :
- tests, y compris en concurrence (`-race`) ;
- intégration PostgreSQL ;
- govulncheck et Gitleaks ;
- analyse Trivy de l'image ;
- validation des unités serveur.

## Déploiement

Un seul serveur Linux, uniquement des composants libres : Podman, PostgreSQL sans interface réseau et Caddy, ou Cloudflare Tunnel.

- **Production** : chaque fusion sur `master` qui touche le code est versionnée automatiquement depuis les [Conventional Commits](https://www.conventionalcommits.org/fr/), publiée avec une attestation de provenance, puis déployée après approbation. En cas d'échec, la version précédente est remise en service.
- **Développement partagé** : chaque fusion sur `develop` est déployée sur une instance séparée, avec des données fictives.

Les procédures d'exploitation sont tenues par les mainteneurs.

## Contribuer

Les contributions sont bienvenues : issues, corrections et nouvelles fonctionnalités.

1. Ouvrir une issue qui décrit le besoin et les critères d'acceptation. Un changement structurant est validé par un mainteneur avant d'être développé.
2. Créer une branche `feat/<issue>-<description>` ou `fix/<issue>-<description>` depuis `develop`.
3. Mettre à jour [`api/openapi.json`](api/openapi.json) avant de modifier une route, et écrire les tests dans la même PR : cas nominal, refus d'autorisation, entrées invalides.
4. Écrire les messages en Conventional Commits (`feat:`, `fix:`, `docs:`…).
5. Lancer `make check` et `make test-integration`, puis ouvrir la PR vers `develop`.

Règles du projet :
- uniquement des données fictives : jamais de données étudiantes réelles ni d'identifiants ISEN ;
- aucun secret ni fichier `.env` dans le dépôt ;
- aucun code mort ;
- jamais de modification d'une migration déjà appliquée.

## Sécurité

Ne signalez pas une vulnérabilité dans une issue publique : contactez directement un mainteneur, en privé.

## Licence

Distribué sous licence [Apache 2.0](LICENSE).

## Mainteneurs

<a href="https://github.com/sony-level"><img src="https://github.com/sony-level.png?size=96" width="48" height="48" alt="sony-level"></a>
