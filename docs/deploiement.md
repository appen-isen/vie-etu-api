# Mise en production

Ce guide installe Studysen sur un serveur Linux, déployé ensuite par la pipeline GitHub. Il suit l'ordre réel de la mise en place, et chaque étape se termine par une vérification. Pour la suite (mises à jour, retour arrière, sauvegardes, pannes), voir [exploitation.md](exploitation.md).

Aucun déploiement sans l'accord du mainteneur. Voir aussi [l'analyse des menaces](security/menaces.md).

## Vue d'ensemble

```text
Internet ─▶ Caddy ─▶ API ─▶ PostgreSQL
            (HTTPS)  (non publiée)  (aucun réseau : socket Unix)
```

- Tout tourne dans des conteneurs Podman, pilotés par systemd (Quadlet).
- Les mots de passe de la base et les clés IAM sont **générés sur le serveur** et n'en sortent jamais.
- La configuration non secrète et les secrets externes (SMTP, SSH, tunnel) vivent dans l'environnement GitHub `production`.
- Chaque fusion sur `master` qui touche le code de production crée une version (`vX.Y.Z`), puis la déploie après ton approbation.

## Choisir le mode de publication

| | Caddy exposé (par défaut) | Cloudflare Tunnel |
| --- | --- | --- |
| Quand | Les ports 80 et 443 du serveur sont libres | Ils sont déjà pris (nginx d'un autre service), ou le serveur n'a pas d'IP publique |
| HTTPS | Certificat Let's Encrypt sur le serveur | Assuré par Cloudflare |
| Confidentialité | Seul le serveur voit le trafic | Cloudflare voit le trafic en clair : accord de l'établissement et DPA requis |
| Réglage | `STUDYSEN_MODE=caddy` (ou absent) | `STUDYSEN_MODE=tunnel` et `TUNNEL_TOKEN` |

Pour savoir si les ports sont libres : `sudo ss -ltnp '( sport = :80 or sport = :443 )'` ne doit rien afficher.

## 1. Préparer le serveur

Debian 13, Ubuntu 24.04 ou Fedora 41+, avec Podman 4.4 ou plus récent. 1 vCPU, 2 Go de RAM et 20 Go de disque suffisent.

```bash
sudo apt update && sudo apt install -y podman git      # Fedora : sudo dnf install -y podman git
podman --version                                       # 4.4 ou plus
```

**Pare-feu (ufw).** Ouvrir SSH, plus 80 et 443 en mode Caddy. Il faut **aussi deux règles pour les conteneurs** : sans elles, ufw bloque le DNS interne de Podman (Caddy ne trouve plus l'API) et la sortie vers Internet (pas de courriels, pas de tunnel). Ces deux règles ne concernent que l'interface `podman1` et n'ouvrent rien depuis Internet.

```bash
sudo ufw allow 22/tcp
sudo ufw allow 80,443/tcp                              # mode Caddy seulement
sudo ufw allow in on podman1 to 10.89.40.1 port 53 proto udp comment 'DNS Podman studysen'
sudo ufw allow in on podman1 to 10.89.40.1 port 53 proto tcp comment 'DNS Podman studysen'
sudo ufw route allow in on podman1 out on "$(ip -o route get 1.1.1.1 | awk '{print $5}')" comment 'sortie conteneurs studysen'
sudo ufw enable && sudo ufw status
```

Avec firewalld (Fedora) : ouvrir `ssh`, `http` et `https`, puis faire les deux tests de la [section DNS des conteneurs](exploitation.md#caddy-ne-joint-pas-lapi-ou-les-conteneurs-nont-pas-internet).

**SSH par clé uniquement**, après avoir vérifié qu'une connexion par clé fonctionne :

```bash
printf 'PasswordAuthentication no\nKbdInteractiveAuthentication no\n' | sudo tee /etc/ssh/sshd_config.d/10-studysen.conf
sudo sshd -t && sudo systemctl reload ssh
```

## 2. Courriel de connexion (Brevo)

L'offre gratuite (300 courriels par jour) suffit.

1. Dans Brevo : *Senders, Domains & Dedicated IPs* → *Domains* → ajouter `studysen.fr`. Publier les enregistrements DNS affichés (code Brevo, SPF, DKIM, DMARC `p=none`), puis cliquer sur *Authenticate*.
2. *Senders* → ajouter `no-reply@studysen.fr`.
3. *SMTP & API* → *SMTP* → générer une clé. Garder l'**identifiant SMTP** et la **clé**, affichée une seule fois.

Détails et vérifications DNS : [iam-email.md](iam-email.md#relais-smtp-réel-brevo-et-équivalents).

## 3. Cloudflare Tunnel (mode tunnel seulement)

Un tunnel **par service** : si un autre `cloudflared` tourne déjà sur le serveur (`pgrep -a cloudflared`), ne pas réutiliser son tunnel. Cloudflare répartirait les requêtes entre les deux connecteurs, et une partie finirait en `502`.

1. *Zero Trust* → *Networks* → *Tunnels* → *Create a tunnel* → *Cloudflared*, nom `studysen`.
2. Copier **seulement le jeton**, la chaîne qui commence par `eyJ`. **Ne pas lancer** la commande d'installation proposée : c'est le conteneur `studysen-cloudflared` qui fait tourner `cloudflared`.
3. *Public hostname* → *Add* :

   | Subdomain | Domain | Type | URL |
   | --- | --- | --- | --- |
   | `api` | `studysen.fr` | `HTTP` | `studysen-caddy:80` |

4. Dans *DNS* → *Records*, l'enregistrement `api` doit être un CNAME vers `<id du tunnel>.cfargotunnel.com`, en **Proxied (nuage orange)**. En « DNS only », l'API est injoignable.

Le jeton du tunnel n'est **pas** un jeton d'API Cloudflare : n'en créer aucun.

## 4. Ouvrir l'accès à la pipeline

Sur ton poste, créer la clé de déploiement et relever l'empreinte du serveur :

```bash
ssh-keygen -t ed25519 -N '' -C studysen-ci -f studysen-ci
ssh-keyscan -t ed25519 <ip du serveur> > known_hosts
ssh-keygen -lf known_hosts        # comparer avec : sudo ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub
```

Sur le serveur : le script crée le compte `studysen-deploy`, limité à la seule commande de déploiement.

```bash
git clone --depth 1 https://github.com/appen-isen/vie-etu-api.git && cd vie-etu-api
sudo ./deploy/install.sh --ci-key "<contenu de studysen-ci.pub>"
# attendu : « compte studysen-deploy prêt pour la pipeline »
```

Vérification depuis ton poste :

```bash
ssh -i studysen-ci studysen-deploy@<ip du serveur> 'ls /'
# attendu : « version invalide : attendu vX.Y.Z » ; la commande n'est jamais exécutée
```

## 5. Configurer GitHub

*Settings* → *Environments* → `production` : exiger ton approbation (*Required reviewers*) et n'autoriser que `master`. Puis :

```bash
env=(--repo appen-isen/vie-etu-api --env production)

gh variable set DEPLOY_HOST     "${env[@]}" --body <ip du serveur>
gh variable set DEPLOY_USER     "${env[@]}" --body studysen-deploy
gh variable set STUDYSEN_DOMAIN "${env[@]}" --body api.studysen.fr
gh variable set IAM_DOMAINS     "${env[@]}" --body etudiant.ecole.fr,ecole.fr      # sans espace
gh variable set IAM_SMTP_FROM   "${env[@]}" --body no-reply@studysen.fr
gh variable set IAM_LINK_ORIGIN "${env[@]}" --body https://studysen.fr

gh secret set DEPLOY_SSH_KEY     "${env[@]}" < studysen-ci
gh secret set DEPLOY_KNOWN_HOSTS "${env[@]}" < known_hosts
gh secret set IAM_SMTP_USER      "${env[@]}"           # saisie demandée
gh secret set IAM_SMTP_PASSWORD  "${env[@]}"           # saisie demandée

# Mode Caddy :
gh variable set ACME_EMAIL "${env[@]}" --body appen@studysen.fr
# Mode tunnel :
gh variable set STUDYSEN_MODE "${env[@]}" --body tunnel
gh secret set TUNNEL_TOKEN "${env[@]}"                 # le jeton eyJ…

shred -u studysen-ci     # la clé privée ne vit plus que dans GitHub
```

Les variables vont en *variable*, les valeurs sensibles en *secret* : ne pas créer le même nom dans les deux. `GITHUB_TOKEN` est fourni par GitHub, il n'y a rien à créer.

Une fois, pour la protection de `master` et des tags : voir [exploitation.md](exploitation.md#réglages-github-à-faire-une-fois).

## 6. Premier déploiement

Fusionner une PR sur `master` : la pipeline crée la version, puis attend ton approbation (*Actions* → la release → *Review deployments*). Pour déployer une version déjà publiée :

```bash
gh workflow run release.yml --repo appen-isen/vie-etu-api --ref master -f version=v0.2.3
```

Le journal du job doit se terminer par `vX.Y.Z en service`, et l'étape *Vérifier l'API publique* doit réussir.

**Vérifier**, depuis n'importe quel poste :

```bash
for i in $(seq 10); do curl -s -o /dev/null -w '%{http_code} ' https://api.studysen.fr/v1/me; done; echo
# attendu : dix 401. L'API répond et exige une session.
```

`https://api.studysen.fr` dans un navigateur affiche `404 page not found` : c'est normal, l'API n'a pas de page d'accueil.

## 7. Premier campus et administrateur APPEN

Opération humaine, faite une seule fois, après vérification de l'identité du président APPEN.

```bash
sudo podman exec -it -u postgres studysen-db psql -d studysen
```

```sql
SET ROLE studysen_migrator;
INSERT INTO studysen.campuses (name) VALUES ('Nantes') RETURNING id;
INSERT INTO studysen.promotions (campus_id, name)
SELECT id, 'CIR 1' FROM studysen.campuses WHERE name = 'Nantes';
```

Le président se connecte avec l'application, relève l'`id` de son compte (`GET /v1/me`), puis :

```sql
SET ROLE studysen_migrator;
INSERT INTO studysen.platform_admins (user_id) VALUES ('<id du compte>');
```

Les campus suivants se créent par l'API (`POST /v1/admin/campuses`). Transfert de mandat : [roles.md](roles.md#administration-globale-appen).

## 8. Sauvegardes hors serveur

Les sauvegardes locales et leur vérification hebdomadaire sont actives dès le premier déploiement. Pour une copie chiffrée hors serveur (Cloudflare R2 ou Backblaze B2, 10 Go gratuits), créer `/etc/studysen/restic.env` :

```bash
sudo install -m 600 /dev/null /etc/studysen/restic.env
sudo tee /etc/studysen/restic.env > /dev/null <<EOF
RESTIC_REPOSITORY=s3:https://<compte>.r2.cloudflarestorage.com/studysen-backups
RESTIC_PASSWORD=$(openssl rand -base64 32)
AWS_ACCESS_KEY_ID=<clé du bucket>
AWS_SECRET_ACCESS_KEY=<secret du bucket>
EOF
```

Recopier `RESTIC_PASSWORD` dans le coffre d'APPEN : sans lui, les sauvegardes sont irrécupérables. Initialisation et restauration : [exploitation.md](exploitation.md#sauvegardes).

## 9. Instance de développement partagée

Une deuxième instance, `api-dev.studysen.fr`, sert à l'équipe mobile pendant le développement ([mobile.md](mobile.md#développer-avec-lapi-partagée)). Elle est déployée à chaque fusion sur `develop`, sans approbation, et reste séparée de la production :

| | Production | Développement |
| --- | --- | --- |
| Branche | `master`, avec une version et ton approbation | `develop`, image `dev-<commit>`, automatique |
| Fichiers et unités | `/etc/studysen`, `studysen-*` | `/etc/studysen-dev`, `studysen-dev-*` |
| Réseau | `10.89.40.0/24` | `10.89.41.0/24` |
| Base, tunnel, compte SSH | les siens | les siens : `studysen-dev-db`, tunnel `studysen-dev`, compte `studysen-dev-deploy` |
| Courriels | Brevo, vraies adresses étudiantes | Mailpit : rien ne part, adresses fictives `@etu.dev.studysen.fr` |

L'API y tourne en mode production, comme l'exige l'[ADR 0004](adr/0004-environnements.md). Elle fait confiance au seul certificat de Mailpit grâce à une autorité créée sur le serveur (`IAM_SMTP_CA_FILE`). Prévoir environ 400 Mo de mémoire en plus (`free -h`).

**1. Cloudflare** : créer un **second tunnel**, `studysen-dev`, sans réutiliser celui de la production, et copier son jeton `eyJ…`. Ajouter deux routes, puis vérifier que leurs CNAME sont en **Proxied** :

| Subdomain | Type | URL |
| --- | --- | --- |
| `api-dev` | `HTTP` | `studysen-dev-api:8080` |
| `mail-dev` | `HTTP` | `studysen-dev-mailpit:8025` |

**2. Pare-feu** : les mêmes règles qu'à l'[étape 1](#1-préparer-le-serveur), pour le réseau de développement :

```bash
sudo ufw allow proto udp from 10.89.41.0/24 to 10.89.41.1 port 53 comment 'DNS Podman studysen-dev'
sudo ufw allow proto tcp from 10.89.41.0/24 to 10.89.41.1 port 53 comment 'DNS Podman studysen-dev'
sudo ufw route allow out on "$(ip -o route get 1.1.1.1 | awk '{print $5}')" from 10.89.41.0/24 comment 'sortie conteneurs studysen-dev'
```

**3. Clé de la pipeline**, distincte de celle de la production. Sur ton poste :

```bash
ssh-keygen -t ed25519 -N '' -C studysen-dev-ci -f studysen-dev-ci
```

Sur le serveur, depuis un clone de `develop` :

```bash
git clone --depth 1 --branch develop https://github.com/appen-isen/vie-etu-api.git vie-etu-api-dev && cd vie-etu-api-dev
sudo ./deploy/dev/install.sh --ci-key "<contenu de studysen-dev-ci.pub>"
# attendu : « compte studysen-dev-deploy prêt pour la pipeline »
```

**4. GitHub** : créer l'environnement `development`, sans approbation, limité à la branche `develop`.

```bash
env=(--repo appen-isen/vie-etu-api --env development)
gh variable set DEPLOY_HOST "${env[@]}" --body <ip du serveur>
gh variable set DEPLOY_USER "${env[@]}" --body studysen-dev-deploy
gh variable set DEV_DOMAIN  "${env[@]}" --body api-dev.studysen.fr
gh secret set DEPLOY_SSH_KEY     "${env[@]}" < studysen-dev-ci
gh secret set DEPLOY_KNOWN_HOSTS "${env[@]}" < known_hosts      # le même fichier que pour la production
gh secret set TUNNEL_TOKEN       "${env[@]}"                    # le jeton du tunnel studysen-dev
shred -u studysen-dev-ci
```

**5. Premier déploiement.** GitHub ne lance automatiquement le workflow `dev.yml` qu'une fois ce fichier présent sur `master`, donc après une première fusion de `develop` vers `master`. Ensuite, chaque fusion sur `develop` déploie l'instance. Pour la lancer à la main :

```bash
gh workflow run dev.yml --repo appen-isen/vie-etu-api --ref develop
```

Le journal se termine par `dev-<commit> en service`, et `https://api-dev.studysen.fr/v1/me` répond `401`.

**6. Accès à Mailpit** pour l'équipe : identifiant `equipe`, mot de passe généré sur le serveur et jamais affiché pendant le déploiement :

```bash
sudo cut -d: -f2- /etc/studysen-dev/mailpit/ui-auth
```

Le transmettre par un canal privé. Il donne accès aux codes de connexion de **tous** les comptes de développement, ce qui est acceptable seulement parce qu'ils sont fictifs.
