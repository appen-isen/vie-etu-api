# IAM, preuve par courriel du pilote

L’[ADR 0005](adr/0005-iam-sans-mot-de-passe.md) et le [module Profils](profils.md)
fixent les frontières de cette PR 2. La preuve donne une continuation temporaire
liée au client. La finalisation en session relève de la PR 3. Aucun échange
avec WebAurion, un fournisseur institutionnel ou le dépôt mobile.

## Critères d’acceptation

| Incrément | Vérification bloquante | Retour arrière |
| --- | --- | --- |
| Contrat, configuration, migration 00003 | Monter depuis la version 2 sans attribuer d’adresse aux profils existants. Écarter toute configuration de recette en production. | Couper le lancement IAM et conserver le schéma additif. |
| Demande et envoi | Un seul message Mailpit contient deux preuves indépendantes. Les limites s’appliquent à l’adresse, à l’IP directe et au contexte. Aucun détail de compte dans la réponse. Une panne de relais rend la preuve inutilisable. | Arrêter les envois et invalider les défis ouverts. |
| Vérification | Un seul succès dans la course entre le lien et le code. Cinq erreurs ferment les deux méthodes. Tester expiration, renvoi, scanners, contexte et rejeu. La création du compte, la continuation et l’audit sont atomiques. | Invalider les continuations et conserver les références de compte. |
| Onboarding | Lire les campus et son profil, compléter le formulaire obligatoire, retrouver le même compte après une autre preuve. Refuser accès étudiant, désactivation et suppression avec la continuation. Préserver les sessions existantes. | Revenir au binaire compatible après révocation et vérifier les refus. |

Les échanges HTTP et PostgreSQL s’exécutent sur une base isolée et des
destinataires fictifs. L’activation de liens sur des appareils physiques,
la délivrabilité et la vérification institutionnelle restent hors lot.

## Lancement et environnement

Sur une installation locale des [fondations](../README.md), exécuter
`make tools` puis `make run` : le point d'entrée unique crée `.env`,
démarre la base, applique les migrations, lance Mailpit et l'API avec le
pilote IAM actif.

- `make setup` crée `.env` avec les secrets locaux aléatoires, dont les deux
  clés IAM de 32 octets en hexadécimal. Un fichier existant est conservé.
  Ne jamais le versionner, le publier ou l’inclure dans un diagnostic.
- `make run` démarre [Mailpit](https://mailpit.axllent.org/docs/install/docker/)
  v1.35.1 épinglé par empreinte puis fournit `APP_ENV=dev` et
  `IAM_EMAIL=mailpit` au processus : c'est le point d'entrée unique du
  développement, qui lance aussi la base et les migrations. SMTP sur
  `127.0.0.1:11025`, interface et
  [API de test](https://mailpit.axllent.org/docs/api-v1/) sur
  `127.0.0.1:18025`. Les messages restent en mémoire, sans relais configuré.
  Les accès à la machine locale et à ce collecteur donnent accès aux preuves.
  Sans activation, les deux routes e-mail sont absentes et aucune continuation
  n’est acceptée. En production, la configuration du pilote bloque le démarrage.
  Les sondes vérifient l’API et PostgreSQL. Un incident SMTP apparaît sur
  l’opération d’envoi et n’affecte pas les autres routes.
- `make seed` ajoute une promotion fictive et son campus de façon
  idempotente. Aucune attestation, aucun compte ni aucune session créés.

Variables facultatives dans `.env`, avec priorité au processus.

| Paramètre | Valeur par défaut et contraintes |
| --- | --- |
| `IAM_DOMAINS` | `campus.example.test`. Liste séparée par des virgules sans espaces, un libellé ASCII en minuscules devant `.example.test`. |
| `IAM_OTP_TTL` | 300 secondes, de 1 à 600 |
| `IAM_LINK_TTL` | 600 secondes, de 1 à 900 |
| `IAM_RESEND_AFTER` | 60 secondes, de 1 à 900 |
| `MAILPIT_SMTP_PORT` | 11025, de 1 à 65535. Pour changer le port publié, définir aussi cette valeur dans `.env` et recréer le collecteur. |

Les paramètres obligatoires `IAM_EMAIL_KEY` et `IAM_OTP_KEY` sont indépendants.
La première utilisation lie leur empreinte commune à la base. Une paire
différente provoque un 503 sur l’émission et la vérification. Restaurer les
clés d’origine et garder les accès fermés en cas de perte. Le pilote accepte
une seule version active. Aucune rotation en ligne ni fusion implicite de
comptes existants. Ne pas supprimer la liaison pour contourner ce refus.

## Relais SMTP réel (Brevo et équivalents)

`IAM_EMAIL=smtp` remplace Mailpit par un relais TLS implicite (port 465),
authentifié par `AUTH PLAIN`. Le mode est accepté en développement comme en
production ; en production, seul l'environnement injecté compte, jamais
`.env`. Les clés du fichier propres à l'autre mode (`MAILPIT_*` en mode
`smtp`, `IAM_SMTP_*` en mode `mailpit`) sont refusées au démarrage.

| Paramètre | Valeur |
| --- | --- |
| `IAM_SMTP_HOST` | Obligatoire. Nom d'hôte sans schéma ni port, par exemple `smtp-relay.brevo.com`. |
| `IAM_SMTP_PORT` | 465 par défaut, TLS implicite, de 1 à 65535. |
| `IAM_SMTP_USER` | Obligatoire. Identifiant du relais (pour Brevo : l'adresse du compte). |
| `IAM_SMTP_PASSWORD` | Obligatoire. Pour Brevo : la clé SMTP du tableau de bord, jamais le mot de passe du compte. |
| `IAM_DOMAINS` | Domaines réels acceptés pour les adresses étudiantes (libellés DNS, au moins un point). |
| `IAM_SMTP_FROM` | Obligatoire en production. Adresse d'expéditeur sur un domaine authentifié chez le relais (SPF, DKIM), par exemple `no-reply@studysen.fr`. En développement, `no-reply@<premier domaine>` par défaut. |
| `IAM_LINK_ORIGIN` | `https://login.studysen.example.test` par défaut. Origine HTTPS sans chemin pour le lien de connexion. |

Lancement en développement : `IAM_EMAIL=smtp make run`. En production :
`APP_ENV=production IAM_EMAIL=smtp` avec toutes les variables dans
l'environnement. Le certificat du relais est vérifié (TLS 1.2 minimum,
`ServerName` = hôte configuré) ; aucun mode clair ni STARTTLS n'est proposé.

Pour Brevo : créer un compte, choisir « Send emails from my app or website »,
générer une clé SMTP (SMTP & API → SMTP), valider l'expéditeur
`no-reply@<domaine>` et publier les enregistrements SPF, DKIM et DMARC
fournis par Brevo sur le domaine. Le quota gratuit (300 courriels/jour)
suffit au pilote. Le sujet devient « Connexion Studysen » et l'expéditeur
`IAM_SMTP_FROM` ; le corps et les preuves sont inchangés.

## Parcours HTTP

Le [contrat de référence](../api/openapi.json) est disponible dans Swagger
en développement. Pour un parcours automatisé, `make test-integration` utilise
des ports aléatoires, des comptes synthétiques et un collecteur indépendant.
Le [test](../tests/integration/email_test.go) montre le calcul des valeurs côté
client sans les afficher. Pour une recette manuelle, utiliser un client HTTP
local sans historique partagé ni télémétrie.

1. Tirer 32 octets aléatoires sur le client et conserver localement ces octets.
   `GET /dev/context` (hors contrat, pilote actif uniquement) ou `make context`
   fournit une paire toute prête : `context_secret` (à conserver) et
   `context_hash` (à envoyer). Sans cette aide, calculer soi-même l’empreinte
   SHA-256 des octets encodée en base64url sans remplissage. Envoyer à
   `POST /v1/auth/email/challenges` un objet JSON avec `email`, par exemple
   `pilote@campus.example.test`, et `context_hash`. Le domaine entier est
   comparé en minuscules. La partie locale conserve casse, points et suffixes.
2. Conserver le `challenge_id` du 202. Ouvrir le message dans Mailpit.
   Le lien contient les paramètres `challenge_id` et `link_token` après
   le caractère `#`. L’origine fixe `https://login.studysen.example.test`
   est fictive, sans site ni association native. Le test extrait le fragment
   localement. Un GET ou HEAD ne valide rien. Ne pas copier le fragment dans
   une URL de requête HTTP, un journal ou un service tiers.
3. Envoyer à `POST /v1/auth/email/verify` le `challenge_id` et
   `context_secret` (les octets initiaux en base64url sans remplissage).
   Ajouter soit `otp` comme chaîne de six chiffres, soit `link_token` et
   `confirmed: true` après confirmation explicite. Une seule méthode par POST.
   La consommation d’une preuve invalide l’autre. Cinq erreurs OTP avec
   contexte valide ferment le défi. L’expiration de l’OTP seule préserve
   un lien encore valide. Un renvoi accepté invalide le défi précédent.
4. Le 200 contient `continuation_token`, `expires_at`, `profile_required`
   et `can_register_passkey=false`. Pour les cinq minutes suivantes, fournir
   le jeton dans `Authorization: Bearer` et le secret initial dans
   `X-Studysen-Context`. Utiliser `GET /v1/campuses` et `GET /v1/me`, puis
   `PATCH /v1/me` avec le [profil obligatoire](profils.md#parcours-et-intégration).
   Après inscription, seul le pseudo reste modifiable par continuation.
   Une autre modification reçoit `403 session_required`. Une demande de
   campus ne vaut jamais attestation. La continuation ne donne accès ni à
   l’annuaire ni aux opérations de fermeture du compte.
5. Le parcours de cette PR s’arrête au profil. Une nouvelle preuve de la même
   boîte retrouve le même UUID et signale l’état du profil en base.

## Exploitation et révocation

Les limites suivantes sont des hypothèses de recette par fenêtre de 15 minutes.
Les dimensions sont partagées entre instances via PostgreSQL. Le serveur utilise
l’IP du pair TCP et ignore les en-têtes de transfert.

| Opération | IP | Contexte | Adresse |
| --- | ---: | ---: | ---: |
| Émission | 60 | 5 | 5 |
| Vérification | 120 | 30 | 30 |

Respecter `Retry-After` sur 429. Les échecs de preuve rendent 401 sans détail
sur l’état du compte. Le serveur attend le commit initial avant SMTP. Seule
une acceptation confirmée et auditée ouvre la vérification. Un arrêt brutal
ou un échec d’audit peut laisser un message reçu inutilisable. Attendre le
délai de renvoi avant un nouvel essai. Les événements `email.sent`,
`email.failed`, `email.rejected` et `email.verified` utilisent un identifiant
opaque de défi et une corrélation HTTP. Les refus sans cible connue et les
limitations sont observables par statut HTTP. Restreindre l’accès à l’audit
et aux journaux PostgreSQL.

Après les essais, arrêter l’API et utiliser `make down` pour arrêter les
services locaux. Le volume SQL est préservé. `make purge`, à lancer
pendant que la base locale fonctionne, efface les quotas expirés et les
preuves échues depuis plus d’une journée. Cette marge préserve le contrôle
du renvoi. Aucune suppression des comptes ou de l’audit par cette commande.

En incident, arrêter les émissions et les vérifications, puis faire exécuter
sur la base du pilote par son propriétaire la révocation des preuves ouvertes.

```sql
UPDATE studysen.auth_challenges
SET invalidated_at = clock_timestamp()
WHERE consumed_at IS NULL AND invalidated_at IS NULL;
```

Contrôler le refus des anciens secrets et reprendre sans `IAM_EMAIL` avec
le schéma conservé. Révoquer également les sessions existantes en cas de
compromission ou de restauration. La descente de migration est refusée après
activation. Une suppression, une suspension ou une nouvelle version de sécurité
invalide les preuves du compte dans la transaction de changement d’état.
L’usage réel suppose un domaine contrôlé, TLS, une politique institutionnelle
validée, la gestion des clés et les tests mobiles. Ces conditions restent ouvertes.
