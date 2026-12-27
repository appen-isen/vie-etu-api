# Déploiement en production

Ce guide décrit une première mise en production sur un seul serveur Linux, avec uniquement des composants libres et gratuits : Podman et Quadlet (systemd), PostgreSQL 16 et Caddy. Aucun déploiement ne doit avoir lieu sans l'accord du mainteneur ; consulter aussi [l'analyse des menaces](security/menaces.md).

## Architecture

```text
Internet ──443──▶ studysen-caddy ──8080──▶ studysen-api ──5432 TLS──▶ studysen-db
                   (Let's Encrypt)          (lecture seule,             (volume
                                             non publiée)                studysen-db)
                     réseau privé Podman « studysen » 10.89.40.0/24
```

Seul Caddy publie des ports. L'API refuse de démarrer si son rôle PostgreSQL a trop de droits, si le schéma n'est pas migré ou si `sslmode` n'est pas `verify-full`.

## Fichiers fournis

| Fichier | Rôle |
| --- | --- |
| `Containerfile` | Cible `api` (binaire statique, distroless, non root, environ 19 Mo) et cible `migrate` (goose et migrations) |
| `deploy/quadlet/*.container`, `*.network`, `*.volume` | Unités systemd générées par Quadlet |
| `deploy/Caddyfile` | TLS automatique, taille des corps bornée, sondes masquées, en-têtes de sécurité |
| `deploy/pg_hba.conf` | TLS et SCRAM obligatoires, deux rôles applicatifs seulement |
| `deploy/env.example` | Modèles des fichiers d'environnement (secrets hors dépôt) |

## Installation (serveur, en root)

1. **Images** : `make image VERSION=<commit>` sur le poste de build, puis transfert (`podman save | ssh … podman load`), ou un registre privé. Remplacer `VERSION` dans `studysen-api.container` et `studysen-migrate.container`.
2. **Répertoire** `/etc/studysen` (0700) :
   - `initdb/` : copier `scripts/roles.sql` et `scripts/database.psql` (0644) ;
   - `pg/` : `server.crt`, `server.key` (0600, propriétaire `70:70`, l'utilisateur postgres de l'image alpine) et `pg_hba.conf` ;
   - `tls/ca.crt` : l'autorité privée qui a signé le certificat de la base, avec `CN` et `subjectAltName` égaux à `studysen-db` ;
   - `db.env`, `migrate.env`, `api.env`, `caddy.env` (0600) d'après `deploy/env.example`. Générer les mots de passe avec `openssl rand -hex 24` et les clés IAM avec `openssl rand -hex 32` ;
   - `Caddyfile`.
3. **Unités** : copier `deploy/quadlet/*` dans `/etc/containers/systemd/`, puis `systemctl daemon-reload` et `systemctl start studysen-caddy` (ce qui démarre la base, la migration puis l'API).
4. **Premier administrateur APPEN** : opération humaine et unique, voir [roles.md](roles.md#administration-globale-appen).
5. **Pare-feu** : n'ouvrir que 22 (SSH par clé), 80 et 443.

Exemple de création du certificat de la base :

```bash
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 825 -subj "/CN=Studysen CA" -keyout ca.key -out tls/ca.crt
openssl req -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -subj "/CN=studysen-db" -keyout pg/server.key -out server.csr
openssl x509 -req -in server.csr -CA tls/ca.crt -CAkey ca.key -CAcreateserial -days 825 \
  -extfile <(printf "subjectAltName=DNS:studysen-db") -out pg/server.crt
chown 70:70 pg/server.key && chmod 600 pg/server.key   # garder ca.key hors du serveur
```

L'API et le migrateur ajoutent `tls/ca.crt` aux autorités publiques du système (`SSL_CERT_DIR`), qui restent nécessaires au relais SMTP.

## Configuration de l'API

- `IAM_EMAIL=smtp` active la connexion, avec un relais transactionnel (offre gratuite Brevo, ou relais de l'établissement). `IAM_DOMAINS` liste les domaines étudiants autorisés ; `IAM_LINK_ORIGIN` est l'origine HTTPS publique.
- `IAM_TRUSTED_PROXIES=10.89.40.0/24` : l'API lit `X-Forwarded-For` uniquement depuis Caddy. Sans ce réglage, toutes les requêtes sembleraient venir de Caddy et les limites d'envoi par IP deviendraient communes à toute la plateforme.
- Sans `IAM_EMAIL`, aucune route de connexion n'existe.

## Exploitation

| Besoin | Commande ou outil |
| --- | --- |
| Journaux | `journalctl -u studysen-api -f` (JSON, sans secret) |
| Mise à jour | Nouvelle image, modifier `VERSION`, `systemctl daemon-reload && systemctl restart studysen-api` (la migration s'exécute avant) |
| Retour arrière | Remettre l'image précédente. Les migrations sont additives ; un retour de schéma est refusé dès qu'il y a des données |
| Sauvegarde | Chaque nuit : `podman exec studysen-db pg_dump -U postgres -Fc studysen > studysen-$(date +%F).dump`, copie chiffrée hors serveur (restic, gratuit) |
| Restauration | Procédure du [guide de développement](developpement.md#restauration-sur-une-base-de-test), à tester sur une base isolée avant d'en avoir besoin |
| Supervision | Uptime Kuma (libre) sur l'URL publique ; `/live` et `/health` sont masqués par Caddy et restent accessibles depuis le réseau privé |

## Vérifié localement

Une chaîne de test reproduisant ces unités a été exécutée avec Podman : base en TLS avec ce `pg_hba.conf`, migrations 1 à 6 appliquées par l'image `migrate`, API en `APP_ENV=production` avec `sslmode=verify-full`, `/live` et `/health` à 200, Swagger à 404, connexion sans TLS refusée par la base, arrêt propre sur SIGTERM. Le générateur Quadlet de Podman 6.2.1 valide les unités. Caddy et Let's Encrypt n'ont pas été testés (il faut un domaine public).
