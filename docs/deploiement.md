# Déploiement en production

Ce guide décrit, commande par commande, une première mise en production sur un seul serveur Linux, avec uniquement des composants libres et gratuits : Podman et Quadlet (systemd), PostgreSQL 16 et Caddy. Aucun déploiement ne doit avoir lieu sans l'accord du mainteneur ; consulter aussi [l'analyse des menaces](security/menaces.md).

Sauf mention contraire, les commandes s'exécutent **en root sur le serveur**. Chaque bloc indique ce qu'il fait et ce qu'on doit obtenir.

## En bref

Une fois le serveur préparé et le compte Brevo créé, l'installation tient en trois commandes :

```bash
git clone --depth 1 --branch v0.1.0 https://github.com/appen-isen/vie-etu-api.git /root/vie-etu-api
cd /root/vie-etu-api
./deploy/install.sh v0.1.0          # ou : ./deploy/install.sh --tunnel v0.1.0
```

Le script pose six questions, génère tous les mots de passe et clés sans les afficher, installe et démarre les services, puis active les sauvegardes. Il ne reste ensuite qu'à désigner le [premier administrateur](#5-premier-campus-et-administrateur-appen) et à brancher la [copie des sauvegardes hors serveur](#copie-hors-serveur-chiffrée-restic).

**Avec la pipeline**, c'est encore plus court : toute la configuration est saisie une fois dans l'environnement GitHub `production`, le serveur est préparé par `./deploy/install.sh --ci-key '<clé publique>'`, et chaque fusion qui modifie le code de production est versionnée et déployée après approbation. Voir [Pipeline jusqu'à la production](#pipeline-jusquà-la-production). Le mode par défaut est **Caddy exposé**, [pourquoi](#caddy-exposé-ou-cloudflare-tunnel--le-défaut-retenu).

## Sommaire

1. [Architecture](#architecture)
2. [Valeurs à choisir avant de commencer](#valeurs-à-choisir-avant-de-commencer)
3. [Préparer le serveur](#1-préparer-le-serveur)
4. [Courriel de connexion (Brevo)](#2-courriel-de-connexion-brevo)
5. [Installer](#3-installer)
6. [Vérifications après démarrage](#4-vérifications-après-démarrage)
7. [Premier campus et administrateur APPEN](#5-premier-campus-et-administrateur-appen)
8. [Pipeline jusqu'à la production](#pipeline-jusquà-la-production)
9. [Sauvegardes](#sauvegardes)
10. [Publication via Cloudflare Tunnel](#publication-via-cloudflare-tunnel)
11. [Exploitation](#exploitation)
12. [Dépannage](#dépannage)


## Architecture

```text
Internet ──443──▶ studysen-caddy ──8080──▶ studysen-api ──socket Unix──▶ studysen-db
                   (Let's Encrypt)          (lecture seule,  (volume        (aucun réseau,
                                             non publiée)    studysen-       volume
                                                             db-socket)      studysen-db)
                     réseau privé Podman « studysen » 10.89.40.0/24 : Caddy et API seulement
```

- Seul Caddy publie des ports.
- PostgreSQL n'a **aucune interface réseau** (`Network=none`, `listen_addresses` vide) : l'API et le migrateur le joignent par son socket Unix, partagé par le volume `studysen-db-socket`, avec un mot de passe SCRAM. Le trafic SQL ne quitte jamais la machine ; il n'y a ni port ni certificat à gérer.
- Le superutilisateur `postgres` n'est accepté que par authentification *peer*, c'est-à-dire depuis le conteneur de la base avec `podman exec -u postgres`. L'API et le migrateur tournent sous un autre UID, sans capacité ni élévation possible : même compromis, ils ne peuvent pas l'utiliser.
- Le migrateur n'a pas de réseau non plus.
- L'API refuse de démarrer si son rôle PostgreSQL a trop de droits, si le schéma n'est pas migré, ou si `DATABASE_URL` n'est ni un socket local ni une connexion TCP en `sslmode=verify-full`.

| Fichier du dépôt | Destination sur le serveur | Rôle |
| --- | --- | --- |
| `Containerfile` | (construit par la pipeline) | Cible `api` (binaire statique, distroless, non root, environ 19 Mo) et cible `migrate` (goose et migrations) |
| `deploy/install.sh` | (lancé depuis le clone) | Installation et mise à jour du serveur |
| `deploy/quadlet/*` | `/etc/containers/systemd/` | Unités systemd générées par Quadlet : réseau, volumes, base, migration, API, Caddy |
| `deploy/quadlet-tunnel/*` | `/etc/containers/systemd/` | Variante [Cloudflare Tunnel](#publication-via-cloudflare-tunnel) |
| `deploy/Caddyfile` | `/etc/studysen/Caddyfile` | TLS automatique, taille des corps bornée, sondes masquées, en-têtes de sécurité |
| `deploy/Caddyfile.tunnel` | `/etc/studysen/Caddyfile.tunnel` | Variante tunnel : HTTP sur le réseau privé |
| `deploy/pg_hba.conf` | `/etc/studysen/pg_hba.conf` | Socket seulement : SCRAM pour les deux rôles applicatifs, *peer* pour `postgres`, tout le reste refusé |
| `scripts/roles.sql`, `scripts/database.psql` | `/etc/studysen/initdb/` | Création des rôles au premier démarrage d'un volume vide |
| `deploy/env.example` | `/etc/studysen/*.env` | Modèles des fichiers d'environnement écrits par le script (secrets hors dépôt) |
| `deploy/deploy.sh` | `/usr/local/sbin/studysen-deploy` | Déploiement d'une version, avec retour arrière |
| `deploy/backup.sh`, `deploy/restore-check.sh` | `/usr/local/sbin/studysen-backup`, `studysen-restore-check` | Sauvegarde et vérification de restauration |
| `deploy/systemd/*` | `/etc/systemd/system/` | Minuteries des sauvegardes |

## Valeurs à choisir avant de commencer

Les exemples de ce guide utilisent les valeurs ci-dessous. Les remplacer partout par les vôtres.

| Valeur | Exemple | Où elle sert |
| --- | --- | --- |
| Nom de l'API | `api.studysen.fr` | DNS, question du script, `STUDYSEN_PUBLIC_URL`, tunnel |
| Origine des liens de connexion | `https://studysen.fr` | `IAM_LINK_ORIGIN` |
| Expéditeur des courriels | `no-reply@studysen.fr` | `IAM_SMTP_FROM`, Brevo |
| Domaines étudiants acceptés | `<domaine étudiant>` (par exemple `etudiant.ecole.fr`) | `IAM_DOMAINS` |
| Adresse du serveur | `203.0.113.10` | DNS, `DEPLOY_HOST` |
| Contact Let's Encrypt | `appen@studysen.fr` | `ACME_EMAIL` |

## 1. Préparer le serveur

**Système** : une distribution maintenue avec Podman 4.4 ou plus récent (Quadlet). Fedora Server 41+, Debian 13 ou Ubuntu 24.04 conviennent ; 1 vCPU, 2 Go de RAM et 20 Go de disque suffisent au pilote.

```bash
# Fedora / RHEL
dnf install -y podman git openssl
# Debian / Ubuntu
apt update && apt install -y podman git openssl

podman --version            # attendu : podman version 4.4 ou plus
```

**SSH par clé uniquement.** Vérifier d'abord qu'on peut se connecter avec une clé, puis couper les mots de passe :

```bash
cat > /etc/ssh/sshd_config.d/10-studysen.conf <<'EOF'
PasswordAuthentication no
KbdInteractiveAuthentication no
PermitRootLogin prohibit-password
EOF
sshd -t && systemctl reload sshd        # sur Debian/Ubuntu : systemctl reload ssh
```

**Pare-feu** : n'ouvrir que 22, 80 et 443 (avec le tunnel Cloudflare, seulement 22).

```bash
# firewalld (Fedora)
firewall-cmd --permanent --add-service=ssh --add-service=http --add-service=https
firewall-cmd --permanent --add-port=443/udp          # HTTP/3
firewall-cmd --reload && firewall-cmd --list-all

# ufw (Debian / Ubuntu)
ufw default deny incoming && ufw allow 22/tcp && ufw allow 80/tcp && ufw allow 443
ufw enable && ufw status verbose
```

**DNS** : créer un enregistrement `A` (et `AAAA` si IPv6) `api.studysen.fr → 203.0.113.10` chez le gestionnaire du domaine, puis vérifier depuis n'importe quel poste :

```bash
dig +short api.studysen.fr A            # attendu : 203.0.113.10
```

Avec le tunnel Cloudflare, ne pas créer cet enregistrement : Cloudflare le crée lui-même.

## 2. Courriel de connexion (Brevo)

À faire avant l'installation, qui demande l'identifiant et la clé SMTP. L'offre gratuite de Brevo (300 courriels par jour) suffit au pilote. Le relais de l'établissement convient aussi, s'il propose SMTP sur TLS implicite (port 465).

1. Créer un compte Brevo, puis *Senders, Domains & Dedicated IPs → Domains → Add a domain* : `studysen.fr`.
2. Publier chez le gestionnaire DNS les enregistrements affichés par Brevo. Exemple de résultat :

   | Type | Nom | Valeur |
   | --- | --- | --- |
   | TXT | `studysen.fr` | `brevo-code:<code fourni>` |
   | TXT | `studysen.fr` | `v=spf1 include:spf.brevo.com ~all` (fusionner avec un SPF existant : un seul enregistrement SPF par nom) |
   | CNAME ou TXT | `brevo1._domainkey.studysen.fr` | valeur DKIM fournie par Brevo |
   | TXT | `_dmarc.studysen.fr` | `v=DMARC1; p=none; rua=mailto:appen@studysen.fr` |

3. Vérifier la propagation, puis cliquer sur *Authenticate* dans Brevo :

   ```bash
   dig +short TXT studysen.fr
   dig +short TXT _dmarc.studysen.fr
   dig +short CNAME brevo1._domainkey.studysen.fr
   ```

4. *Senders → Add a sender* : `no-reply@studysen.fr`.
5. *SMTP & API → SMTP → Generate a new SMTP key*. Noter l'**identifiant SMTP** affiché et la **clé** (affichée une seule fois) : le script d'installation les demande. Ne jamais utiliser le mot de passe du compte Brevo.
6. Tester le relais depuis le serveur, sans envoyer de message :

   ```bash
   openssl s_client -quiet -connect smtp-relay.brevo.com:465 -servername smtp-relay.brevo.com </dev/null 2>&1 | head -n 3
   # attendu : verify return:1 puis une bannière « 220 … ESMTP »
   ```

Passer `p=none` à `p=quarantine` dans DMARC une fois les premiers envois vérifiés. Détails dans [iam-email.md](iam-email.md#relais-smtp-réel-brevo-et-équivalents).

## 3. Installer

Les images `v0.1.0` existent après la première release (voir [Publier une version](#publier-une-version)) : tant que le serveur n'est pas prêt, laisser en attente ou rejeter le job *Déployer en production*. Si les paquets GHCR sont privés, se connecter d'abord avec un jeton GitHub en lecture seule (`read:packages`) :

```bash
podman login ghcr.io -u '<compte GitHub>'   # le jeton est demandé ensuite, sans écho
```

Puis, depuis un clone du dépôt **à la version déployée** :

```bash
git clone --depth 1 --branch v0.1.0 https://github.com/appen-isen/vie-etu-api.git /root/vie-etu-api
cd /root/vie-etu-api
./deploy/install.sh v0.1.0
```

Exemple de session (les saisies masquées n'apparaissent pas ; entrée vide = valeur entre crochets) :

```text
Nom public de l'API (ex. api.studysen.fr) : api.studysen.fr
Adresse de contact Let's Encrypt : appen@studysen.fr
Domaines des adresses étudiantes, séparés par des virgules : etudiant.ecole.fr
Origine HTTPS des liens de connexion [https://api.studysen.fr] : https://studysen.fr
Expéditeur des courriels (domaine authentifié chez le relais) [no-reply@studysen.fr] :
Relais SMTP (TLS implicite, port 465) [smtp-relay.brevo.com] :
Identifiant SMTP : 8f1e2a001@smtp-brevo.com
Clé SMTP (saisie masquée) :
2027-01-05T09:00:01Z créé : /etc/studysen/db.env
2027-01-05T09:00:01Z créé : /etc/studysen/migrate.env
2027-01-05T09:00:01Z créé : /etc/studysen/api.env
2027-01-05T09:00:01Z créé : /etc/studysen/caddy.env
2027-01-05T09:00:01Z fichiers installés
2027-01-05T09:00:01Z téléchargement de v0.1.0
2027-01-05T09:00:40Z v0.1.0 en service
```

Une réponse invalide (domaine mal formé, adresse avec un nom affiché ou un retour à la ligne…) est redemandée.

**Ce que fait le script**, dans l'ordre :

1. vérifie Podman 4.4 ou plus récent et le générateur Quadlet ;
2. refuse de continuer si l'installation est partielle (par exemple `db.env` présent mais `api.env` absent), ou si le volume de la base existe sans `db.env` : ses mots de passe seraient perdus ;
3. écrit `db.env`, `migrate.env`, `api.env` et `caddy.env` en `0600` dans `/etc/studysen` (`0700`). Les mots de passe (24 octets) et les deux clés IAM (32 octets) sont tirés de `/dev/urandom` et passés par l'entrée standard : ils n'apparaissent ni à l'écran, ni dans l'historique du shell, ni dans la liste des processus. **Un fichier existant n'est jamais remplacé** ;
4. installe `pg_hba.conf`, les scripts d'initialisation de la base, le Caddyfile, les unités Quadlet, `studysen-deploy`, `studysen-backup`, `studysen-restore-check` et les minuteries, puis valide les unités avec le générateur Quadlet ;
5. au premier passage : télécharge les deux images, les active sous `:current`, démarre Caddy (qui entraîne la base, la migration et l'API) et attend que `/health` réponde ; aux passages suivants : relance Caddy puis délègue à `studysen-deploy` (migration, contrôle de santé, retour arrière) ;
6. active les minuteries de sauvegarde et de vérification de restauration.

**Installation sans questions** (automatisation) : chaque réponse peut être fournie par la variable du même nom. Sans terminal, les valeurs par défaut s'appliquent ; une réponse sans défaut manquante arrête le script.

```bash
read -rsp 'Clé SMTP : ' IAM_SMTP_PASSWORD && export IAM_SMTP_PASSWORD
STUDYSEN_DOMAIN=api.studysen.fr ACME_EMAIL=appen@studysen.fr IAM_DOMAINS=etudiant.ecole.fr \
IAM_LINK_ORIGIN=https://studysen.fr IAM_SMTP_USER=8f1e2a001@smtp-brevo.com \
  ./deploy/install.sh v0.1.0 < /dev/null
unset IAM_SMTP_PASSWORD
```

**Relancer le script** est sans risque : il ne pose plus de questions, conserve les fichiers d'environnement et leurs secrets, réinstalle les fichiers du dépôt et passe à la version indiquée. C'est la façon de mettre à jour les unités ou les scripts après un changement du dépôt :

```bash
git -C /root/vie-etu-api fetch --depth 1 origin tag v0.2.0 && git -C /root/vie-etu-api checkout v0.2.0
./deploy/install.sh v0.2.0
```

Pour modifier une valeur saisie (par exemple les domaines étudiants), éditer `/etc/studysen/api.env` puis `systemctl restart studysen-api`. Les variables sont décrites dans [`deploy/env.example`](../deploy/env.example) et ci-dessous.

| Variable | Exemple | Effet |
| --- | --- | --- |
| `APP_ENV` | `production` | Active les contrôles stricts : pas de mode démo, pas de domaine `.example.test`, expéditeur obligatoire |
| `DATABASE_URL` | `postgres://studysen_api:…@/studysen?host=/run/postgresql` | Socket local ; une base distante exigerait `sslmode=verify-full` |
| `IAM_EMAIL` | `smtp` | Active la connexion par courriel. Sans cette variable, aucune route de connexion n'existe |
| `IAM_EMAIL_KEY`, `IAM_OTP_KEY` | 64 caractères hexadécimaux | Deux clés distinctes ; les changer invalide les défis en cours et rend les adresses déjà enregistrées introuvables |
| `IAM_DOMAINS` | `etudiant.ecole.fr,ecole.fr` | Domaines des adresses étudiantes acceptées, séparés par des virgules |
| `IAM_LINK_ORIGIN` | `https://studysen.fr` | Origine HTTPS sans chemin du lien envoyé par courriel |
| `IAM_SMTP_FROM` | `no-reply@studysen.fr` | Adresse simple, sur un domaine authentifié chez le relais. Un nom affiché, un retour à la ligne ou un caractère non ASCII est refusé |
| `IAM_TRUSTED_PROXIES` | `10.89.40.0/24` | L'API lit `X-Forwarded-For` uniquement depuis Caddy. Sans ce réglage, toutes les requêtes sembleraient venir de Caddy et les limites d'envoi par IP deviendraient communes à toute la plateforme |

Une valeur invalide arrête l'API au démarrage avec un message explicite dans `journalctl -u studysen-api`, par exemple `IAM_SMTP_FROM requis en production`.

Les unités Quadlet sont actives au démarrage du serveur grâce à leur section `[Install]` : `systemctl enable` est inutile (et refusé pour une unité générée). Le premier démarrage de la base crée les rôles `studysen_migrator` et `studysen_api` depuis `/etc/studysen/initdb`. Ces scripts ne s'exécutent **que sur un volume vide** : changer `db.env` ensuite ne change pas les mots de passe (voir [Rotation des secrets](#rotation-des-secrets)).

Suivre le démarrage :

```bash
journalctl -f -u studysen-db -u studysen-migrate -u studysen-api -u studysen-caddy
```

## 4. Vérifications après démarrage

```bash
systemctl --no-pager status studysen-db studysen-migrate studysen-api studysen-caddy
# attendu : db, api et caddy « active (running) », migrate « active (exited) »

podman ps --format '{{.Names}}  {{.Status}}'
# attendu : studysen-db (healthy), studysen-api, studysen-caddy

# Migrations appliquées
podman exec -u postgres studysen-db psql -d studysen -Atc \
  "SELECT max(version_id) FROM goose_db_version WHERE is_applied"
# attendu : le numéro de la dernière migration, par exemple 10

# Santé de l'API depuis le réseau privé
podman exec studysen-caddy wget -qO- http://studysen-api:8080/health
# attendu : {"environnement":"production","status":"ok"}

# Depuis Internet : TLS valide, route protégée, sondes masquées
curl -sS -o /dev/null -w '%{http_code}\n' https://api.studysen.fr/v1/me       # attendu : 401
curl -sS -o /dev/null -w '%{http_code}\n' https://api.studysen.fr/health      # attendu : 404
curl -sSI https://api.studysen.fr/v1/me | grep -i strict-transport-security   # attendu : max-age=31536000…

# La base n'a aucune interface réseau
podman inspect studysen-db --format '{{.HostConfig.NetworkMode}}'              # attendu : none

# Le superutilisateur est refusé hors de l'utilisateur système postgres
podman exec studysen-db psql -U postgres -d studysen -c 'SELECT 1'
# attendu : FATAL:  Peer authentication failed for user "postgres"
```

## 5. Premier campus et administrateur APPEN

C'est une opération humaine, faite une seule fois, après vérification de l'identité du président APPEN. Les routes d'administration exigent un administrateur : le premier campus et le premier mandat sont donc créés en SQL, avec le rôle propriétaire du schéma (`studysen_migrator`).

```bash
podman exec -it -u postgres studysen-db psql -d studysen
```

```sql
SET ROLE studysen_migrator;
INSERT INTO studysen.campuses (name) VALUES ('Nantes') RETURNING id;
INSERT INTO studysen.promotions (campus_id, name)
SELECT id, 'CIR 1' FROM studysen.campuses WHERE name = 'Nantes' RETURNING id;
```

Le président APPEN se connecte ensuite avec l'application et récupère l'`id` de son compte (champ `id` de `GET /v1/me`). Puis :

```sql
SET ROLE studysen_migrator;
INSERT INTO studysen.platform_admins (user_id) VALUES ('<id du compte du président>');
SELECT user_id, granted_at FROM studysen.platform_admins WHERE ended_at IS NULL;
```

Les campus et promotions suivants se créent ensuite par l'API (`POST /v1/admin/campuses`). Les agents scolaires se provisionnent de la même façon, voir [heures.md](heures.md) ; le transfert de mandat, voir [roles.md](roles.md#administration-globale-appen).

## Pipeline jusqu'à la production

Chaque vérification tourne **une seule fois** par changement :

| Workflow | Déclencheur | Rôle | En cas d'échec |
| --- | --- | --- | --- |
| `pr.yml` | PR vers `master` ou `develop` | Ce qui protège la production : tests unitaires, `-race` et scripts serveur ; govulncheck et Gitleaks ; intégration PostgreSQL et couverture ; construction des images, Trivy, validation Caddy, Quadlet et systemd | La PR ne peut pas être fusionnée (jobs exigés par la protection de branche) |
| `ci.yml` | push sur `master` ou `develop` (après fusion) | Le reste : format, `go vet`, golangci-lint, Staticcheck et code mort, actionlint, contrat OpenAPI, `go mod tidy` | Une **PR de retour arrière** est ouverte automatiquement (`revert/<commit>`) |
| `release.yml` | `ci.yml` réussie sur `master` (après fusion) | Ne relance aucun test. S'arrête si aucun fichier déterminant n'a changé ; sinon calcule la version, construit, analyse, publie et atteste les images, **crée le tag et la release**, puis déploie après approbation ([détails](#versions-et-tags-automatiques)) | Rien n'est publié si la CI a échoué ; après déploiement, **retour automatique à la version précédente** si l'API publique ne répond pas |
| `release.yml` (lancement manuel) | *Run workflow* avec une version | Redéploie une version déjà publiée, sans reconstruire : retour arrière ou réapplication de la configuration | Version refusée si le tag n'est pas sur `master` ou si les images ne sont pas attestées |

Les retours arrière restent sous contrôle humain là où ils touchent au code : la PR de retour arrière n'est fusionnée qu'après revue (la fermer si un correctif arrive à la place). GitHub ne lance pas les workflows sur une PR ouverte par le jeton de la pipeline : pour obtenir les vérifications de `pr.yml` sur cette PR, la fermer puis la rouvrir. Activer *Settings → Actions → General → Allow GitHub Actions to create and approve pull requests* pour que la pipeline puisse l'ouvrir.

Avec la pipeline, **toute la configuration vit dans l'environnement GitHub `production`** : on n'installe rien à la main sur le serveur au-delà d'une préparation unique, et un changement de configuration se fait dans GitHub puis par un déploiement. Le job de déploiement, approuvé par le mainteneur :

1. vérifie que la configuration requise est complète ;
2. se connecte au serveur par SSH avec une clé limitée à `studysen-deploy --config-stdin <version>` ;
3. envoie la configuration sur l'entrée standard de la connexion : jamais en argument, jamais dans les journaux ;
4. sur le serveur, `studysen-deploy` n'accepte que les clés prévues, sans caractère de contrôle, puis :
   - télécharge les images ;
   - extrait de l'image de migration (publiée et attestée) les fichiers de déploiement **de la même version** et les installe ;
   - applique la configuration ; au premier déploiement, il génère sur le serveur les mots de passe de la base et les clés IAM ;
   - passe la main au `studysen-deploy` **de la version déployée** : un correctif du script de déploiement s'applique dès ce déploiement, pas au suivant ;
   - attend que la base soit prête (y compris sa première initialisation), migre, redémarre l'API puis Caddy et vérifie la santé ;
5. en cas d'échec de santé, il remet en service l'image **et la configuration** précédentes ;
6. le job contrôle enfin que l'API publique répond `401` sur `/v1/me` (six essais sur une minute). Sinon, il redéploie la version qui était en service avant, annoncée par le serveur au début du déploiement, avec la configuration actuelle, et le job reste en échec.

Toutes les actions sont épinglées par empreinte et tenues à jour par Dependabot.

**Ce qui reste hors de GitHub, volontairement** : les mots de passe PostgreSQL et les clés IAM (`IAM_EMAIL_KEY`, `IAM_OTP_KEY`). Ils sont générés sur le serveur et n'en sortent jamais. Une fuite des secrets GitHub ne donne donc ni la base ni la possibilité de retrouver les adresses enregistrées ; il suffirait de révoquer la clé SMTP, la clé de déploiement et le jeton du tunnel.

### Caddy exposé ou Cloudflare Tunnel : le défaut retenu

**Par défaut : Caddy exposé** (`STUDYSEN_MODE` absent ou `caddy`). C'est le choix le plus sûr et le plus propre pour Studysen :

| Critère | Caddy exposé | Cloudflare Tunnel |
| --- | --- | --- |
| Qui voit le trafic en clair | seulement le serveur | Cloudflare aussi : codes de connexion, jetons de session, publications |
| Données personnelles | aucun sous-traitant supplémentaire | société américaine : DPA, registre des traitements et accord de l'établissement requis |
| Dépendance | aucune (Let's Encrypt seulement pour délivrer le certificat) | panne ou changement d'offre de Cloudflare = API inaccessible |
| Surface exposée | 80 et 443, servis par Caddy, sondes masquées, corps bornés | aucun port entrant |
| Protection contre les abus | limites de débit de l'API, pare-feu | en plus : anti-DDoS et règles de limitation de Cloudflare |

Le tunnel ne protège que contre des attaques réseau volumétriques, peu probables pour un pilote étudiant, alors que son coût pèse sur la confidentialité des données de tous les utilisateurs. Le passer en `STUDYSEN_MODE=tunnel` reste possible, sans autre changement, si l'établissement l'exige (serveur sans IP publique, attaques avérées) et après les accords cités. Voir [Publication via Cloudflare Tunnel](#publication-via-cloudflare-tunnel).

### Variables et secrets de l'environnement `production`

| Nom | Type | Requis | Exemple | Effet |
| --- | --- | --- | --- | --- |
| `DEPLOY_HOST` | variable | oui | `203.0.113.10` | Serveur cible |
| `DEPLOY_USER` | variable | oui | `studysen-deploy` | Compte SSH limité au déploiement |
| `DEPLOY_SSH_KEY` | secret | oui | clé privée ed25519 (recommandée) ou RSA d'au moins 3072 bits, sans passphrase | Clé de la pipeline |
| `DEPLOY_KNOWN_HOSTS` | secret | oui | sortie vérifiée de `ssh-keyscan` | Empêche une interception de la connexion SSH |
| `STUDYSEN_MODE` | variable | non | `caddy` (défaut) ou `tunnel` | Mode de publication |
| `STUDYSEN_DOMAIN` | variable | oui | `api.studysen.fr` | Nom public ; sert aussi à l'URL de l'environnement et au contrôle final |
| `ACME_EMAIL` | variable | en mode `caddy` | `appen@studysen.fr` | Contact Let's Encrypt |
| `TUNNEL_TOKEN` | secret | en mode `tunnel` | jeton du tunnel | Connexion de `cloudflared` |
| `IAM_DOMAINS` | variable | oui | `etudiant.ecole.fr,ecole.fr` | Domaines des adresses étudiantes |
| `IAM_SMTP_FROM` | variable | oui | `no-reply@studysen.fr` | Expéditeur des courriels |
| `IAM_LINK_ORIGIN` | variable | non | `https://studysen.fr` | Origine des liens ; défaut : `https://<STUDYSEN_DOMAIN>` au premier déploiement |
| `IAM_SMTP_HOST` | variable | non | `smtp-relay.brevo.com` (défaut) | Relais SMTP |
| `IAM_SMTP_USER` | secret | oui | identifiant SMTP Brevo | Authentification au relais |
| `IAM_SMTP_PASSWORD` | secret | oui | clé SMTP Brevo | Authentification au relais |

Une variable facultative absente garde la valeur déjà enregistrée sur le serveur. Une valeur invalide (domaine mal formé, adresse avec un nom affiché, retour à la ligne…) arrête le déploiement **avant** toute modification, sans afficher la valeur.

### Préparer le serveur pour la pipeline (une fois)

Sur le poste d'administration, créer la clé de déploiement et relever l'empreinte du serveur :

```bash
ssh-keygen -t ed25519 -N '' -C studysen-ci -f studysen-ci
# ou, si une clé RSA est imposée : ssh-keygen -t rsa -b 4096 -N '' -C studysen-ci -f studysen-ci
# studysen-ci     : clé privée, pour le secret DEPLOY_SSH_KEY
# studysen-ci.pub : clé publique, pour le serveur

ssh-keyscan -t ed25519 203.0.113.10 > known_hosts
ssh-keygen -lf known_hosts
# Comparer avec l'empreinte lue sur le serveur : ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub
```

Sur le serveur, après l'[étape 1](#1-préparer-le-serveur), en root :

```bash
git clone --depth 1 https://github.com/appen-isen/vie-etu-api.git /root/vie-etu-api
cd /root/vie-etu-api
./deploy/install.sh --ci-key "$(cat studysen-ci.pub)"   # clé publique copiée sur le serveur
# attendu : « compte studysen-deploy prêt pour la pipeline »
```

Inutile de créer le compte à l'avance : le script crée le compte système `studysen-deploy` s'il n'existe pas, une règle sudo limitée à `/usr/local/sbin/studysen-deploy` (vérifiée par `visudo`), installe `studysen-deploy` et écrit `authorized_keys` avec une commande imposée. Il n'accepte qu'une clé publique ed25519 ou RSA d'au moins 3072 bits, sur une ligne, sans option : il la décode avec `ssh-keygen` et refuse une clé tronquée, trop courte ou d'un autre type (DSA). La passphrase est absente par nécessité : la pipeline ne peut pas en saisir ; la clé est protégée par le secret d'environnement, l'approbation de chaque déploiement et la commande imposée.

```text
command="sudo /usr/local/sbin/studysen-deploy --config-stdin \"$SSH_ORIGINAL_COMMAND\"",no-pty,no-port-forwarding,no-agent-forwarding,no-X11-forwarding ssh-ed25519 AAAA… studysen-ci
```

Aucun secret n'est créé à cette étape et rien ne démarre : le premier déploiement de la pipeline installe tout. Le clone ne sert plus ensuite, les déploiements suivants utilisant les fichiers contenus dans l'image. Si les paquets GHCR sont privés : `podman login ghcr.io` en root (voir l'[étape 3](#3-installer)).

Test depuis le poste d'administration :

```bash
ssh -i studysen-ci studysen-deploy@203.0.113.10 'ls /'
# attendu : « version invalide : attendu vX.Y.Z » — la commande demandée n'est jamais exécutée
```

### Configurer GitHub (une fois)

Dans l'interface :

1. *Settings → Environments → New environment* `production` : cocher *Required reviewers* (le mainteneur), et dans *Deployment branches and tags* n'autoriser que `master` (la release et le redéploiement manuel s'exécutent sur `master`).
2. Dans cet environnement, ajouter les variables et secrets du [tableau](#variables-et-secrets-de-lenvironnement-production).
3. *Settings → Rules → Rulesets* : protéger `master` (pas de push direct, branche à jour avant fusion, jobs de `pr.yml` exigés : *Tests unitaires, concurrence et scripts serveur*, *Vulnérabilités et secrets*, *Intégration PostgreSQL et couverture*, *Image et analyse*) et les tags `v*` (voir ci-dessous).

Ou avec la CLI GitHub (`gh auth login` au préalable), depuis le poste d'administration :

```bash
repo=appen-isen/vie-etu-api
env=(--repo "$repo" --env production)

gh api -X PUT "repos/$repo/environments/production" --input - <<EOF
{"reviewers":[{"type":"User","id":$(gh api users/<login du mainteneur> --jq .id)}],
 "deployment_branch_policy":{"protected_branches":false,"custom_branch_policies":true}}
EOF
gh api -X POST "repos/$repo/environments/production/deployment-branch-policies" -f name=master -f type=branch

# Variables (valeurs non secrètes)
gh variable set DEPLOY_HOST "${env[@]}" --body 203.0.113.10
gh variable set DEPLOY_USER "${env[@]}" --body studysen-deploy
gh variable set STUDYSEN_DOMAIN "${env[@]}" --body api.studysen.fr
gh variable set ACME_EMAIL "${env[@]}" --body appen@studysen.fr
gh variable set IAM_DOMAINS "${env[@]}" --body etudiant.ecole.fr
gh variable set IAM_SMTP_FROM "${env[@]}" --body no-reply@studysen.fr
gh variable set IAM_LINK_ORIGIN "${env[@]}" --body https://studysen.fr

# Secrets : lus depuis un fichier ou saisis sans écho, jamais tapés en argument
gh secret set DEPLOY_SSH_KEY "${env[@]}" < studysen-ci
gh secret set DEPLOY_KNOWN_HOSTS "${env[@]}" < known_hosts
gh secret set IAM_SMTP_USER "${env[@]}"        # saisie demandée
gh secret set IAM_SMTP_PASSWORD "${env[@]}"    # saisie demandée

gh variable list "${env[@]}" && gh secret list "${env[@]}"
shred -u studysen-ci                            # la clé privée ne vit plus que dans GitHub
```

Pour le tunnel : `gh variable set STUDYSEN_MODE "${env[@]}" --body tunnel` et `gh secret set TUNNEL_TOKEN "${env[@]}"`.

### Versions et tags automatiques

Personne ne crée de tag à la main : la pipeline décide s'il faut une nouvelle version, la numérote et crée le tag.

1. Une PR est fusionnée sur `master` ; `ci.yml` passe sur le commit fusionné.
2. `release.yml` démarre alors (`workflow_run`) et lance [`scripts/release-version.sh`](../scripts/release-version.sh) sur ce commit.
3. Le script ne retient que les commits, depuis le dernier tag, qui touchent un **fichier déterminant** pour la production :

   | Déclenche une mise en production | Ne déclenche rien |
   | --- | --- |
   | `cmd/`, `internal/` (hors `*_test.go`), `api/`, `migrations/`, `go.mod`, `go.sum`, `Containerfile`, `.containerignore`, `deploy/` (hors `env.example`), `scripts/roles.sql`, `scripts/database.psql` | documentation, `README.md`, `tests/`, tests Go, `.github/`, `Makefile`, scripts de développement |

   Aucun fichier déterminant : la release s'arrête avec la note « pas de mise en production ».
4. Le numéro suit [SemVer](https://semver.org/lang/fr/) d'après les [Conventional Commits](https://www.conventionalcommits.org/fr/) retenus :

   | Commit | Version suivante, depuis `v0.4.2` | depuis `v1.4.2` |
   | --- | --- | --- |
   | `fix:`, `refactor:`, `perf:`, `chore(deps):`… | `v0.4.3` | `v1.4.3` |
   | `feat:` | `v0.5.0` | `v1.5.0` |
   | `feat!:`, `fix(api)!:` ou `BREAKING CHANGE:` dans le corps | `v0.5.0` (avant 1.0, une rupture reste mineure) | `v2.0.0` |

   Le changement le plus fort l'emporte. Premier tag : `v0.1.0`. Le passage à `v1.0.0` est une décision humaine : ajouter le pied `Release-As: v1.0.0` au message du commit (ou de la fusion) concerné. Un numéro inférieur au calcul est refusé.
5. Les images sont construites, analysées par Trivy, publiées sur GHCR et attestées ; **ensuite seulement**, le tag annoté `vX.Y.Z` et la release GitHub (notes générées depuis la version précédente) sont créés.
6. Le déploiement attend l'approbation du mainteneur dans l'environnement `production`.

Le tag est immuable : une version publiée n'est jamais déplacée ni supprimée, une correction donne une nouvelle version. Deux règles protègent les tags `v*`. Seuls les administrateurs du dépôt (rôle `5`) et l'application GitHub Actions en créent. Personne, administrateurs compris, ne peut déplacer ni supprimer un tag publié :

```bash
repo=appen-isen/vie-etu-api
actions=$(gh api /apps/github-actions --jq .id)     # identifiant de l'application GitHub Actions
gh api -X POST "repos/$repo/rulesets" --input - <<EOF
{"name":"versions : création","target":"tag","enforcement":"active",
 "conditions":{"ref_name":{"include":["refs/tags/v*"],"exclude":[]}},
 "rules":[{"type":"creation"}],
 "bypass_actors":[{"actor_id":5,"actor_type":"RepositoryRole","bypass_mode":"always"},
                  {"actor_id":$actions,"actor_type":"Integration","bypass_mode":"always"}]}
EOF
gh api -X POST "repos/$repo/rulesets" --input - <<'EOF'
{"name":"versions : immuables","target":"tag","enforcement":"active",
 "conditions":{"ref_name":{"include":["refs/tags/v*"],"exclude":[]}},
 "rules":[{"type":"update"},{"type":"deletion"}],
 "bypass_actors":[]}
EOF
gh api "repos/$repo/rulesets" --jq '.[] | [.name, .target, .enforcement] | @tsv'
```

### Publier une version

Fusionner la PR, c'est tout :

```bash
gh pr merge <numéro> --repo appen-isen/vie-etu-api --merge
gh run watch --repo appen-isen/vie-etu-api        # CI après fusion, puis release
gh release list --repo appen-isen/vie-etu-api --limit 3
```

Puis approuver le job *Déployer en production* : onglet *Actions* → la release → *Review deployments* → *Approve and deploy*. Prévoir la version avant de fusionner, depuis un clone à jour :

```bash
git fetch --tags origin && bash scripts/release-version.sh origin/master
# exemple : 3 commit(s) déterminant(s) depuis v0.4.2, minor : v0.5.0
```

Vérifier la provenance d'une image publiée :

```bash
gh attestation verify oci://ghcr.io/appen-isen/vie-etu-api:v0.1.0 --repo appen-isen/vie-etu-api
```

### Redéployer une version existante (retour arrière, nouvelle configuration)

Après un changement de variable ou de secret dans GitHub, ou pour revenir à une version précédente :

```bash
gh workflow run release.yml --repo appen-isen/vie-etu-api --ref master -f version=v0.1.0
gh run watch --repo appen-isen/vie-etu-api
```

Le job *Vérifier la version à redéployer* contrôle que le tag existe, qu'il est sur `master` et que les deux images portent l'attestation de cette pipeline. Le déploiement demande ensuite la même approbation. Les migrations n'étant jamais annulées, revenir à une version plus ancienne suppose que celle-ci fonctionne avec le schéma actuel : c'est le cas tant que les migrations restent additives.

## Sauvegardes

| Élément | Rôle |
| --- | --- |
| `deploy/backup.sh` → `/usr/local/sbin/studysen-backup` | `pg_dump` au format custom, relu par `pg_restore --list` avant d'être conservé (une archive tronquée est jetée), droits `0600`, rotation des copies locales (`STUDYSEN_BACKUP_KEEP`, 7 par défaut) dans `/var/lib/studysen/backups` |
| Copie hors serveur | Si `/etc/studysen/restic.env` existe : restic chiffre l'archive **avant** l'envoi, puis garde 7 sauvegardes quotidiennes, 4 hebdomadaires et 12 mensuelles. Le fournisseur ne voit que des données chiffrées |
| `deploy/restore-check.sh` → `/usr/local/sbin/studysen-restore-check` | Chaque semaine, restaure la dernière archive dans un PostgreSQL jetable **sans réseau** et vérifie les migrations et le schéma |
| `deploy/systemd/studysen-backup.timer`, `studysen-restore-check.timer` | Sauvegarde à 3 h 15 (plus un délai aléatoire), vérification le dimanche à 5 h ; `Persistent=true` rattrape un serveur éteint |

### Installation

`install.sh` installe les deux scripts et active les minuteries. Contrôle :

```bash
systemctl list-timers 'studysen-*'
# attendu : les deux minuteries avec leur prochaine exécution
```

Première sauvegarde et première vérification, à la main :

```bash
studysen-backup
# attendu : « archive vérifiée : studysen-20270105T031512Z.dump (… octets) »
#           puis « aucune copie hors serveur configurée » tant que restic.env n'existe pas
ls -l /var/lib/studysen/backups            # attendu : fichiers -rw------- root

studysen-restore-check
# attendu : « restauration vérifiée : 10 migrations, N comptes »
```

### Copie hors serveur chiffrée (restic)

Stockage gratuit compatible S3 : Cloudflare R2 ou Backblaze B2 (10 Go offerts chacun).

1. **Cloudflare R2** : *R2 → Create bucket* `studysen-backups`, puis *Manage R2 API Tokens → Create API token* avec *Object Read & Write* limité à ce bucket. Noter l'*Access Key ID*, la *Secret Access Key* et l'URL S3 `https://<compte>.r2.cloudflarestorage.com`.
   **Backblaze B2** : *Buckets → Create a Bucket* (privé), puis *Application Keys → Add a New Application Key* limitée à ce bucket. L'URL S3 est affichée sur le bucket, par exemple `https://s3.eu-central-003.backblazeb2.com`.
2. Créer le fichier :

   ```bash
   umask 077
   cat > /etc/studysen/restic.env <<EOF
   RESTIC_REPOSITORY=s3:https://<compte>.r2.cloudflarestorage.com/studysen-backups
   RESTIC_PASSWORD=$(openssl rand -base64 32)
   AWS_ACCESS_KEY_ID=<access key id>
   AWS_SECRET_ACCESS_KEY=<secret access key>
   EOF
   nano /etc/studysen/restic.env               # remplacer les valeurs entre chevrons
   grep RESTIC_PASSWORD /etc/studysen/restic.env   # recopier dans le coffre d'APPEN, puis effacer l'écran
   ```

   Pour B2 : `RESTIC_REPOSITORY=s3:https://s3.eu-central-003.backblazeb2.com/studysen-backups`.

3. Définir un raccourci pour les commandes restic manuelles (même image et même cache que le script) :

   ```bash
   restic() {
     podman run --rm -it --env-file /etc/studysen/restic.env --hostname studysen \
       -v /var/lib/studysen/backups:/backups:ro,Z -v studysen-restic-cache:/root/.cache/restic \
       docker.io/restic/restic:0.20.0@sha256:93999df80d4ac6cb148e82d2ef1fe6a81996f17ff535e772723538211b31555a "$@"
   }
   restic init           # une seule fois ; attendu : « created restic repository … »
   studysen-backup       # attendu, en fin de sortie : « sauvegarde terminée »
   restic snapshots      # attendu : une ligne tag studysen, chemin /backups/studysen-….dump
   restic check          # attendu : « no errors were found »
   ```

Conserver le `RESTIC_PASSWORD` **hors du serveur** (gestionnaire de mots de passe du bureau APPEN) : sans lui, les sauvegardes sont irrécupérables.

### Restaurer

Récupérer une archive depuis le dépôt distant (serveur perdu ou archive locale effacée) :

```bash
install -d -m 0700 /root/restore
podman run --rm --env-file /etc/studysen/restic.env -v /root/restore:/restore:Z \
  -v studysen-restic-cache:/root/.cache/restic \
  docker.io/restic/restic:0.20.0@sha256:93999df80d4ac6cb148e82d2ef1fe6a81996f17ff535e772723538211b31555a \
  restore latest --tag studysen --target /restore
ls /root/restore/backups

# Prouver qu'elle se restaure, dans une base jetable sans réseau
studysen-restore-check /root/restore/backups/studysen-20270105T031512Z.dump
```

La remise en service réelle d'une sauvegarde suit la [procédure de restauration](developpement.md#restauration-sur-une-base-de-test) : base vide avec les deux rôles, `database.psql`, `pg_restore`, migrations, puis **révocation de toutes les sessions** restaurées.

### Suivi

```bash
systemctl list-timers 'studysen-*'
journalctl -u studysen-backup -n 50 --no-pager
journalctl -u studysen-restore-check -n 20 --no-pager
systemctl is-failed studysen-backup.service studysen-restore-check.service   # attendu : inactive
```

Une alerte sur l'échec de ces services (par exemple via Uptime Kuma, en mode *push*) reste à brancher.

## Publication via Cloudflare Tunnel

Alternative à l'ouverture des ports 80 et 443 : `cloudflared` établit une connexion **sortante** vers Cloudflare, qui reçoit le trafic HTTPS et le transmet à Caddy sur le réseau privé.

| | Caddy exposé (par défaut) | Cloudflare Tunnel |
| --- | --- | --- |
| Ports entrants | 80, 443 | aucun (seul SSH, à restreindre) |
| IP du serveur | publique | masquée |
| TLS | Let's Encrypt sur le serveur | terminé chez Cloudflare, puis tunnel chiffré |
| Protection | pare-feu du serveur | anti-DDoS, WAF et règles de limitation de débit de Cloudflare (offre gratuite) |
| Coût | gratuit | gratuit (domaine géré dans Cloudflare) |

### Côté Cloudflare

1. Le domaine `studysen.fr` doit être géré par Cloudflare (serveurs de noms Cloudflare).
2. *Zero Trust → Networks → Tunnels → Create a tunnel* → type **Cloudflared** → nom `studysen`. À l'étape *Install connector*, copier uniquement le **jeton** (la longue chaîne après `--token`), sans lancer la commande proposée.
3. *Published application routes* (ou *Public hostname*) → *Add* :

   | Champ | Valeur |
   | --- | --- |
   | Subdomain | `api` |
   | Domain | `studysen.fr` |
   | Path | vide |
   | Service type | `HTTP` |
   | URL | `studysen-caddy:80` |

   Cloudflare crée lui-même l'enregistrement DNS `api.studysen.fr`.

4. Recommandé : *SSL/TLS → Overview* en **Full** ; *SSL/TLS → Edge Certificates* : activer HSTS et *Always Use HTTPS* ; *Security → WAF → Rate limiting rules* : par exemple 20 requêtes par minute et par IP sur le chemin commençant par `/v1/auth/`.

### Côté serveur

Avec la pipeline : `STUDYSEN_MODE=tunnel` et le secret `TUNNEL_TOKEN` dans l'environnement `production`, puis un déploiement. À la main : installer avec `--tunnel` ; le script demande le jeton (saisie masquée), l'écrit en `0600` dans `/etc/studysen/cloudflared.env`, installe `Caddyfile.tunnel` et les unités `deploy/quadlet-tunnel/*` (Caddy sans port publié, plus `studysen-cloudflared`), et ne demande pas l'adresse Let's Encrypt. Sur un serveur déjà installé en mode exposé, la même commande bascule vers le tunnel ; relancer sans `--tunnel` revient à Caddy exposé.

```bash
cd /root/vie-etu-api
./deploy/install.sh --tunnel v0.1.0
# Jeton du tunnel Cloudflare (saisie masquée) :

journalctl -u studysen-cloudflared -n 20 --no-pager
# attendu : plusieurs « Registered tunnel connection »
curl -sS -o /dev/null -w '%{http_code}\n' https://api.studysen.fr/v1/me     # attendu : 401
```

Puis fermer 80 et 443 :

```bash
firewall-cmd --permanent --remove-service=http --remove-service=https --remove-port=443/udp && firewall-cmd --reload
# ou : ufw delete allow 80/tcp && ufw delete allow 443
```

Garder `IAM_TRUSTED_PROXIES=10.89.40.0/24` : Caddy relaie l'adresse réelle du client, placée par Cloudflare dans `X-Forwarded-For`. Supprimer l'enregistrement `A` direct vers le serveur s'il existait, sinon l'IP reste publique.

**Point de vigilance (données personnelles)** : Cloudflare déchiffre le trafic à sa périphérie et voit donc en clair les échanges, y compris les codes de connexion et les jetons. C'est une société américaine. L'utiliser exige l'accord de l'établissement et d'APPEN, un contrat de sous-traitance (DPA de Cloudflare) et une mention dans le registre des traitements. À défaut, rester sur Caddy exposé, éventuellement derrière le pare-feu de l'établissement.

## Exploitation

| Besoin | Commande |
| --- | --- |
| Journaux de l'API | `journalctl -u studysen-api -f` (JSON, sans secret) ; filtrer une requête : `journalctl -u studysen-api -g '<X-Request-ID>'` |
| Journaux d'accès | `journalctl -u studysen-caddy -f` |
| État des services | `systemctl --no-pager status 'studysen-*'` |
| Mise à jour | Fusionner la PR : la pipeline versionne et publie, puis approuver le déploiement dans GitHub ; à la main : `studysen-deploy v0.2.0` |
| Changer la configuration | Modifier la variable ou le secret dans l'environnement `production`, puis [redéployer la version en service](#redéployer-une-version-existante-retour-arrière-nouvelle-configuration) |
| Retour arrière | Automatique si l'API ne répond pas après le déploiement (image et configuration) ; sinon [redéployer la version précédente](#redéployer-une-version-existante-retour-arrière-nouvelle-configuration) ou `studysen-deploy <version précédente>`. Les migrations sont additives et ne sont jamais annulées |
| Version en service | `podman image inspect localhost/studysen-api:current --format '{{index .Labels "org.opencontainers.image.version"}}'` |
| Sauvegarde | Automatique chaque nuit, voir [Sauvegardes](#sauvegardes) ; à la main : `studysen-backup` |
| Restauration | Vérifiée chaque semaine par `studysen-restore-check` ; restauration réelle : [procédure](developpement.md#restauration-sur-une-base-de-test) |
| Supervision | Uptime Kuma (libre) sur `https://api.studysen.fr/v1/me`, statut attendu 401 ; `/live` et `/health` sont masqués par Caddy et restent accessibles depuis le réseau privé |

Exemple de déploiement manuel et sa sortie :

```bash
studysen-deploy v0.2.0
# 2027-01-05T10:00:00Z téléchargement de v0.2.0
# 2027-01-05T10:00:20Z migration
# 2027-01-05T10:00:25Z redémarrage de l'API
# 2027-01-05T10:00:31Z v0.2.0 en service
```

Si la migration échoue, l'API n'est pas redémarrée et le script sort en erreur (« migration échouée »). Si l'API ne répond pas, l'image précédente est remise en service (« version précédente rétablie »).

### Mettre à jour la configuration

Après modification d'un fichier de `/etc/studysen` :

```bash
systemctl restart studysen-api        # api.env
systemctl restart studysen-caddy      # Caddyfile ou caddy.env
podman exec studysen-caddy caddy validate --config /etc/caddy/Caddyfile   # avant de redémarrer Caddy
```

Après une nouvelle version des fichiers du dépôt (unités, scripts) : placer le clone sur cette version et relancer `./deploy/install.sh v0.2.0`, voir [Relancer le script](#3-installer).

### Rotation des secrets

| Secret | Procédure |
| --- | --- |
| Mot de passe `studysen_api` ou `studysen_migrator` | `podman exec -it -u postgres studysen-db psql -d studysen -c "\password studysen_api"`, reporter la valeur dans `api.env` (ou `migrate.env`) et `db.env`, puis `systemctl restart studysen-api` |
| Clé SMTP Brevo | Générer une nouvelle clé, la mettre dans `api.env`, `systemctl restart studysen-api`, puis supprimer l'ancienne dans Brevo |
| Clé de déploiement | Nouvelle paire `ssh-keygen`, remplacer `authorized_keys` et le secret `DEPLOY_SSH_KEY` |
| Jeton du tunnel | *Zero Trust → Tunnels → studysen → Refresh token*, mettre à jour `cloudflared.env`, `systemctl restart studysen-cloudflared` |
| `IAM_EMAIL_KEY`, `IAM_OTP_KEY` | Ne pas changer sans procédure dédiée : les adresses enregistrées sont indexées par `IAM_EMAIL_KEY` |

## Dépannage

| Symptôme | Commande de diagnostic | Cause fréquente |
| --- | --- | --- |
| `studysen-api` redémarre en boucle | `journalctl -u studysen-api -n 30 --no-pager` | Variable invalide ou manquante (message explicite), migration absente, droits de rôle trop larges |
| `studysen-migrate` en échec | `journalctl -u studysen-migrate -n 30 --no-pager` | Mot de passe du migrateur différent de celui du volume, base pas encore prête. L'unité abandonne après 10 essais en 5 minutes ; `studysen-deploy` la relance |
| `password authentication failed for user "studysen_migrator"` alors que les fichiers `.env` sont intacts | `journalctl -u studysen-db --no-pager \| grep -E "Permission denied\|Skipping initialization"` | Première initialisation interrompue : la base a redémarré sans ses rôles. Si le volume est vide (aucune migration réussie) : `systemctl stop studysen-migrate studysen-db`, `podman volume rm studysen-db studysen-db-socket`, puis redéployer |
| `connection to server on socket "/run/postgresql/.s.PGSQL.5432" failed: No such file or directory` | `systemctl status studysen-db` puis `podman volume inspect studysen-db-socket` | Base arrêtée ou pas encore prête (le migrateur réessaie seul), volume du socket absent des unités |
| `Peer authentication failed for user "postgres"` | — | Commande lancée sans `-u postgres` : utiliser `podman exec -u postgres studysen-db …` |
| `install.sh` : « installation partielle » ou « le volume studysen-db existe » | `ls -l /etc/studysen` puis `podman volume ls` | Un fichier `.env` a été supprimé : le restaurer depuis une sauvegarde du serveur. Ne supprimer le volume que pour repartir d'une base vide |
| Unité introuvable après copie | `/usr/libexec/podman/quadlet -dryrun` | Erreur de syntaxe dans un `.container`, ou `systemctl daemon-reload` oublié |
| Certificat Let's Encrypt absent | `journalctl -u studysen-caddy -g acme` | DNS pas encore propagé, port 80 fermé |
| Aucun courriel reçu | `journalctl -u studysen-api -g email` puis *Transactional → Logs* dans Brevo | Expéditeur non validé, domaine non authentifié, quota atteint |
| Toutes les connexions limitées (429) | `grep IAM_TRUSTED_PROXIES /etc/studysen/api.env` | Proxy de confiance absent : tout le trafic semble venir de Caddy |
| Le job de déploiement échoue en SSH | `journalctl -u sshd -n 20` sur le serveur | `DEPLOY_KNOWN_HOSTS` incorrect, clé ou `authorized_keys` mal formés |
