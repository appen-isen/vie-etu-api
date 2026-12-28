# Développement local

Ce guide complète le [README](../README.md). Le déploiement de production est décrit dans [deploiement.md](deploiement.md).

## Prérequis détaillés

Linux, Git, Make, Bash, Go 1.27.5 (avec compilateur C pour `-race`), OpenSSL, Podman rootless et un fournisseur Compose compatible `--wait` et `config --format json`. Les tests d'intégration ajoutent curl, Python 3 et les utilitaires GNU. `make tools` installe dans `.tools/bin` les versions épinglées de goose, golangci-lint, staticcheck, govulncheck, gitleaks et actionlint.

## Environnement

`make run` est le point d'entrée unique. Il crée `.env` s'il est absent (sans jamais l'écraser), démarre PostgreSQL et applique les migrations, lance Mailpit puis l'API avec la connexion par courriel active (`IAM_EMAIL=mailpit`).

| Cible | Usage |
| --- | --- |
| `make up` / `make down` | Démarrer ou arrêter la base seule (le volume est conservé) |
| `make migrate` / `make status` | Appliquer ou lister les migrations Goose |
| `make seed` | Référentiel fictif : campus, promotion, trois clubs (idempotent) |
| `make purge` | Purger les défis d'authentification expirés |
| `make db-shell` | psql interactif (compte `postgres`, base `studysen`) |
| `make db-ui` | Adminer sur <http://127.0.0.1:18081> (serveur `db`, compte `studysen_api`, mot de passe `API_PASSWORD` de `.env`) |
| `make context` | Paire `context_secret` / `context_hash` pour tester la connexion dans Swagger |
| `make clean` / `make reset` | Tout supprimer (développement uniquement) / tout supprimer puis recréer |

Points d'accès en développement :

- API sur <http://127.0.0.1:8080> et Swagger sur <http://127.0.0.1:8080/swagger/index.html> ;
- Mailpit sur <http://127.0.0.1:18025> (codes et liens de connexion) ;
- paire de contexte sur <http://127.0.0.1:8080/dev/context>.

Le protocole de recette de la connexion est dans [iam-email.md](iam-email.md). Une base neuve ne contient aucun compte. Pour tester un vrai relais SMTP, lancer `IAM_EMAIL=smtp make run` après avoir renseigné les variables `IAM_SMTP_*` et `IAM_DOMAINS` dans `.env`.

## Configuration

Il n'y a qu'un fichier local, `.env`, créé par `make setup` avec les droits 0600 et jamais versionné ; `.env.example` sert de modèle. En développement, `.env` est lu et les variables du shell priment. En production, seul l'environnement injecté compte.

- `APP_ENV` vaut `dev` ou `production` ; il est obligatoire.
- `DATABASE_URL` : URL PostgreSQL avec un seul paramètre. En TCP, `sslmode` : en développement, hôte local et `disable` ou `verify-full` ; en production, `verify-full` obligatoire. Par socket Unix (forme retenue en production), l'URL n'a ni hôte ni port et `host` désigne le répertoire du socket : `postgres://studysen_api:…@/studysen?host=/run/postgresql`.
- `HTTP_PORT` : de 1 à 65535, 8080 par défaut.
- `IAM_EMAIL` (`mailpit` ou `smtp`) active la connexion ; les autres clés `IAM_*` sont décrites dans [sessions.md](sessions.md#configuration-du-serveur).

L'API n'utilise que `API_PASSWORD`. Les secrets du migrateur et du superutilisateur servent à l'outillage. Au lancement, une requête bornée vérifie le schéma et les privilèges avant d'ouvrir le port.

| Sonde | Réponse |
| --- | --- |
| `GET /live` | 200 `status=ok`, sans appel à PostgreSQL |
| `GET /health` | 200 `status=ok` ou 503 `status=db_unreachable` (ping de 2 s au plus) |

Les réponses portent `X-Request-ID`. Les journaux JSON sur stdout donnent la route, la méthode, le statut et la durée, jamais les secrets. SIGINT et SIGTERM déclenchent un arrêt propre.

## Vérifications

| Commande | Contenu |
| --- | --- |
| `make test` | Tests unitaires et de contrat, sans base |
| `make docs` | Contrat OpenAPI comparé au routeur |
| `make check` | Format, vet, build, tests, lint (golangci-lint, staticcheck, code mort U1000, actionlint), couverture, sécurité (govulncheck, Gitleaks), `-race` |
| `make test-deploy` | Script de déploiement serveur, avec des doublures de `podman` et `systemctl` |
| `make test-integration` | PostgreSQL et Mailpit éphémères : migrations, droits, restauration, parcours HTTP, pannes et signaux |
| `make coverage-all` | Couverture combinée unitaire et intégration |

## Migrations et restauration

Ne jamais modifier une version déjà appliquée : ajouter une migration Goose numérotée, la tester sur une base isolée, et privilégier l'additif. Un seul opérateur applique les versions ; en cas d'échec, lancer `make status` puis réessayer. La migration 00001 accepte un retour arrière sur schéma vide ; les suivantes le refusent dès qu'il existe des données.

### Restauration sur une base de test

1. Faire un `pg_dump -Fc` de la source, puis créer une base cible vide avec les deux rôles techniques.
2. Lancer `psql -X --single-transaction -d <cible> -f scripts/database.psql` (droits et schéma par défaut), puis `pg_restore --single-transaction --exit-on-error -d <cible> sauvegarde.dump`.
3. Rejouer les migrations Goose, invalider les sessions restaurées, puis réconcilier les suspensions et les retraits postérieurs à la sauvegarde. Le test d'intégration couvre ce scénario sur une base jetable.

### Transition depuis l'ancien format

Si `.env.dev`, `.env.db` et `.env.iam` existent, fusionner leurs variables dans `.env` en conservant les valeurs (le volume SQL garde les anciens mots de passe), puis supprimer ces trois fichiers. Sinon, repartir de zéro avec `make reset`.
