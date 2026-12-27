# IAM — conception du pilote

La PR 1 traduit [l’ADR 0005](adr/0005-iam-sans-mot-de-passe.md) en
[contrats OpenAPI 3.1.1](../api/iam.draft.json) et en modèle relationnel.
Le [lot Profils](profils.md) avance le contrôle de session, les affiliations
et le cycle de vie du compte avec la migration 00002. Voir le
[contrat embarqué](../api/openapi.json) pour les opérations en service.
La [PR 2](iam-email.md) raccorde les défis e-mail, la continuation et
l’onboarding à la migration 00003. Les sessions restent préparées par les
tests jusqu’à la PR 3. La suite distingue les étapes du modèle cible.

## Frontières du monolithe

```text
Client non fiable
    │ HTTPS
    ▼
internal/httpapi ── appel avec contexte et délai ──► internal/identity
                                                       │       │
                                     transaction pgx ──┘       └── après commit
                                              ▼                         ▼
                                    PostgreSQL / studysen         SMTP / Mailpit
                                              ▲
                           Attestations fictives hors API publique
```

Le diagramme décrit la cible. Chaque composant est ajouté avec son premier
usage. Le pilote reste isolé du serveur standard conformément à
[l’ADR 0004](adr/0004-environnements.md).

| Propriétaire | Décision et limite |
| --- | --- |
| `cmd/api` et configuration | Assembler les dépendances, valider délais, origines, domaines et clés au lancement. Aucune migration automatique, aucune activation implicite de données fictives. |
| `internal/httpapi` | Borner et décoder strictement le corps, refuser les champs inconnus ou dupliqués, extraire les preuves, traduire les erreurs et générer `X-Request-ID`. Écarter les secrets des journaux, y compris les en-têtes et les URL brutes. |
| `internal/identity` | Vérifier les preuves et leur but, le titulaire, son état et ses habilitations actuelles. Porter les écritures pgx et l’audit dans la transaction du cas d’usage. Déléguer la validation cryptographique WebAuthn à la bibliothèque retenue en PR 5. |
| Domaine de la ressource | Charger et filtrer les ressources dans le périmètre accordé, y compris listes et totaux, avant pagination. Recontrôler l’état métier à l’écriture. Aucun rôle global ne court-circuite ce contrôle. |
| Relais SMTP | Recevoir le destinataire et les deux preuves seulement pendant l’envoi. Le pilote utilise une boîte jetable sans relais externe. Une panne de messagerie ne bloque pas la connexion par Passkey. |

Une adresse vérifiée identifie une boîte. Une attestation active établit la
scolarité. Les mandats autorisent des actions précises. Une Passkey récente avec
vérification de l’utilisateur (UV) est une condition supplémentaire pour les
opérations sensibles. Appliquer la [matrice des permissions](adr/0005-iam-sans-mot-de-passe.md#matrice-des-permissions)
même si le compte cumule plusieurs rôles.

## Contrat et étapes de livraison

| Lot | Opérations préparées | Condition d’ouverture |
| --- | --- | --- |
| PR 2 | Demande et vérification e-mail, ajout de la continuation sur `/v1/me` | Compte issu d’une preuve valide. Le profil reste limité à son titulaire. L’affiliation vaut `null` et l’enrôlement de clé reste indisponible tant que ces capacités ne sont pas livrées. |
| PR 3 | Création et renouvellement de session, liste et révocation individuelle ou globale | Vérification de l’état du compte à chaque appel, rotation atomique et perte immédiate des droits retirés. Préparer en interne la suspension sans exposer de commande privilégiée. |
| PR 5 | Passkeys, récupération et suspension administrative | Validation WebAuthn réelle, autorité de suspension et circuit de récupération approuvés. Ne publier la demande de récupération qu’avec un traitement effectif. |

Les délégations de clubs attendent le module propriétaire. Les PR 4 et 6
concernent respectivement le client et la recette. Aucun changement mobile ici.

**Règle de publication.** Déplacer chaque opération et ses composants utilisés
dans `api/openapi.json` avec sa route et ses tests sur le vrai routeur. Ne garder
dans le contrat de conception que les opérations différées. Retirer les variantes
de sécurité indisponibles lors du transfert. Le pilote accepte la continuation sur
`/v1/me` et pour lire les campus nécessaires à la création du profil. Continuer de vérifier les refus. Supprimer le brouillon et
son contrôle de non-publication lorsque la dernière opération est transférée.

### Preuves et décisions d’accès

| Opération | Preuve et portée |
| --- | --- |
| Demande e-mail ou début de connexion par Passkey | Le client tire 32 octets aléatoires et conserve leur valeur. `context_hash` transporte SHA-256 de ces octets en base64url sans remplissage. Aucun rôle, campus ou destinataire de redirection accepté. |
| Vérification e-mail | `challenge_id`, `context_secret` et une seule alternative. OTP sous forme de six chiffres, ou `link_token` avec `confirmed=true`. La confirmation traduit un geste du client. L’API doit aussi vérifier la preuve et le contexte. GET et HEAD n’ont aucun effet. |
| Continuation | `Authorization: Bearer` et secret initial dans `X-Studysen-Context`. Vérifier ensemble les deux empreintes et le but. Autoriser seulement le profil, la première clé ordinaire et une finalisation unique. |
| Session | Jeton d’accès dans `Authorization: Bearer`. Réserver le jeton de renouvellement au corps de `POST /v1/auth/sessions/refresh`. Aucun droit embarqué dans les jetons. |
| Connexion WebAuthn | Pour `purpose=login`, requête découvrable, contexte initial puis assertion avec le secret de contexte. Une assertion vérifiée délivre une continuation. Aucun identifiant institutionnel. |
| Renforcement WebAuthn | Pour `purpose=step_up`, exiger une session active aux deux appels. Lier la cérémonie à l’acteur, à la session, à l’action et à la cible vérifiée. Après UV, conserver côté serveur une autorisation à usage unique consommée avec l’écriture. Aucun nouveau jeton d’accès. |

Les deux opérations communes aux modes `login` et `step_up` annoncent les deux
alternatives de sécurité [OpenAPI](https://spec.openapis.org/oas/v3.1.1.html#security-requirement-object).
Le schéma du corps ne peut pas rendre un en-tête obligatoire en fonction de
`purpose`. En PR 5, rejeter un renforcement anonyme et toute divergence avec
le but enregistré. Une session invalide ne doit jamais provoquer un repli
vers une connexion anonyme.

La cible d’un retrait de clé est son identifiant de gestion, celle d’une
suspension est l’identifiant du compte concerné. Pour l’ajout d’une clé ou
la fermeture globale, déduire le compte de la session et refuser tout autre
`target_id`. L’ouverture d’une session ne confère aucun droit étudiant par défaut.

Le profil JSON des [cérémonies WebAuthn](https://www.w3.org/TR/webauthn-3/#sctn-rp-operations)
est limité aux champs nécessaires au pilote, sans extension demandée. Utiliser
un alias public dans les options, conserver les octets signés à l’identique et
vérifier le lien entre `id`, `rawId` et le compte. Le compteur seul ne suffit
pas pour refuser une clé synchronisée. Les essais natifs restent obligatoires.

## Modèle relationnel et migrations logiques

Chaque lot reçoit ses migrations Goose additives au premier usage. Ne pas
modifier `00001_studysen.sql`. Les relations sont dans `studysen`. Sauf mention
contraire, choisir une clé primaire UUID opaque, des instants UTC en
`timestamptz`, des empreintes de 32 octets en `bytea` et des références sans
suppression en cascade. Aucune clé HMAC en base. Les noms de colonnes et les
bornes de transport sont des propositions techniques pour la revue.

### PR 2 — compte, courriel et audit

| Relation | Attributs significatifs | Contraintes et accès |
| --- | --- | --- |
| `users` | `id`, `email_hmac`, `email_key_version`, `email_verified_at`, `pseudonym`, `pseudonym_key`, `suspended_at`, `security_version` | Unicité de la boîte sous chaque version de clé, pseudonyme et forme normalisée tous deux absents ou présents, unicité de la forme normalisée. Version de sécurité positive. La suspension conserve les réservations. |
| `auth_challenges` | `id`, `purpose`, `issued_at`, `expires_at`, `consumed_at`, `invalidated_at`, `context_hash`, `user_id` vers `users` si identifié | Échéance postérieure à l’émission. Consommation et invalidation mutuellement exclusives. Contraintes par but ci-dessous. |
| `auth_rate_limits` | Dimension, HMAC du sujet, début de fenêtre, expiration, compteur | Clé composée par dimension, sujet et fenêtre. Incrément atomique et purge par échéance. Comptages distincts de l’adresse, de l’IP et du contexte, au-delà d’un renvoi. |
| `security_audit_events` | Instant, acteur éventuel vers `users`, action, identifiant opaque de cible, périmètre, résultat, raison codifiée et `request_id` | Insertion seulement pour l’API, lecture séparée et contrôlée. Pas de texte libre, adresse, secret ou corps de requête. Historique indépendant de la purge des challenges. |

**Challenge e-mail.** La cible est l’empreinte de l’adresse avec version de
clé. Enregistrer `otp_hmac`, version de clé OTP distincte, `otp_expires_at`,
`failed_attempts` entre 0 et 5, `link_hash` et `link_expires_at`. L’échéance de la ligne couvre
les deux méthodes. Vérifier celle de chaque preuve séparément, y compris si
les durées configurées changent. Une seule ligne ouverte par cible et but
avec index unique partiel sur les deux dates terminales nulles. Fermer
explicitement la ligne périmée avant remplacement. Aucun test de l’heure
courante dans le prédicat d’index.

**Continuation.** Autre ligne de `auth_challenges` avec but distinct,
utilisateur obligatoire, empreinte unique du secret de continuation,
contexte, méthode, instant de preuve et version de sécurité du compte.
Interdire les champs OTP et lien. Une lecture du profil ne la consomme pas.
La finalisation prévue en PR 3 devra réussir une seule fois avant expiration.

**Unicité et rotation.** Une empreinte par boîte ne garantit pas une personne
unique. Pour le pilote, une clé de recherche active par jeu de données. Avant
toute rotation, sérialiser émission et vérification sur une même cible stable
pendant la transition, rechercher avec toutes les versions en lecture et écrire
uniquement avec la version courante. Une contrainte par version seule ne suffit
pas. Bloquer les correspondances ambiguës. Aucun rapprochement automatique
d’adresses différentes ou réattribuées. Une perte de la clé de recherche
nécessite une procédure de reprise approuvée.

### PR 3 — affiliation et sessions

| Relation | Attributs significatifs | Contraintes et accès |
| --- | --- | --- |
| `campuses`, `promotions` | Identifiants, `promotions.campus_id` vers `campuses` | Unicité du couple campus et promotion pour la référence composée. Données fictives provisionnées hors API. |
| `student_identities` | `user_id` vers `users`, source, référence opaque, `campus_id`, `promotion_id`, vérification, début, fin et retrait | Unicité du couple source et référence. Une ligne courante par compte pour le pilote. Référence composée vers la promotion du campus. À chaque lecture, exiger vérification, début atteint, fin non atteinte et absence de retrait. |
| `sessions` | `user_id` vers `users`, empreinte d’accès unique, version de sécurité, méthode, dernière preuve, activité, échéances d’accès, d’inactivité et absolue, révocation et raison | Une famille par connexion. Les échéances effectives sont bornées par l’échéance absolue. Index par propriétaire, activité et identifiant pour les pages de sessions actives. |
| `session_refresh_tokens` | `session_id` vers `sessions`, génération, empreinte unique, émission et consommation | Clé composée session et génération. Index unique partiel sur la session pour la génération non consommée. Conserver les empreintes antérieures jusqu’à expiration de la famille pour reconnaître un rejeu. |

Le pilote maintient le rattachement courant et audite ses modifications.
Un changement de campus ou de promotion retire les droits antérieurs.
L’autorisation scolaire est indépendante d’une adhésion. L’application lit
les référentiels et attestations sans pouvoir se les attribuer.

### PR 5 — Passkeys et administration

- `passkey_credentials` référence `users`. Distinguer l’UUID de gestion de
  l’identifiant WebAuthn binaire unique. Conserver clé publique, compteur,
  indicateurs de sauvegarde, création, dernière utilisation et révocation.
  Le user handle est l’identifiant stable du compte encodé en octets.
- Étendre `auth_challenges` pour l’enregistrement, la connexion et le
  renforcement. Conserver le contexte de la bibliothèque et une échéance
  courte. L’enregistrement référence une session ou une continuation récente.
  La connexion découvrable identifie le titulaire à la vérification.
  Le renforcement exige session, action et cible liées au titulaire.
- Toute administration requiert une permission explicite et UV récente.
  Aucune table universelle de rôles ni périmètre sans référence vérifiable.
  Introduire les mandats avec leurs propriétaires. Ne jamais déduire une
  permission scolaire de la présidence APPEN.

## Transactions et scénarios de refus

Protéger les mutations par des transactions bornées. Pour les ressources
communes, verrouiller d’abord la cible e-mail si nécessaire, puis les comptes
dans un ordre stable, la session, enfin la preuve ou la clé. Recharger et
revérifier l’état après attente du verrou, y compris l’heure et la version de
sécurité. Les refus qui consomment un essai ou révoquent une famille doivent
être persistés avant de répondre. Sur échec de commit, ne délivrer aucun secret.

| Cas concurrent ou dégradé | Effet attendu en base et vérification à livrer |
| --- | --- |
| Deux envois ou renvoi contre confirmation | Sérialiser sur la cible même au premier envoi, indépendamment de la fenêtre de quota. L’index unique arbitre toute insertion concurrente. Invalider l’ancien défi avant insertion. Après commit, envoyer hors transaction. Un échec SMTP tardif ne peut invalider que son propre défi encore ouvert. |
| Lien contre OTP | Le gagnant ferme la ligne, retrouve ou crée le compte, ajoute continuation et audit dans la même transaction. L’autre reçoit un refus générique. À cinq essais erronés, les deux preuves sont invalidées. L’expiration seule du code laisse le lien valide jusqu’à sa propre échéance. |
| Finalisation contre suspension | Vérifier version, état et profil sous verrou. Consommer la continuation et créer famille, génération initiale et audit ensemble. La suspension incrémente la version et révoque toutes les preuves liées, y compris par empreinte de boîte. |
| Deux renouvellements | Consommer et remplacer les deux secrets sous verrou. Le second usage d’une génération consommée révoque la famille, même après plusieurs rotations. Un secret inconnu ne révoque rien. Une réponse perdue peut exiger une reconnexion. |
| Changement de privilège, départ ou retrait de preuve scolaire | Recontrôler la portée sur la ressource dans la transaction. Révoquer les sessions et continuations antérieures à une élévation de privilèges. Une fermeture globale empêche une ancienne continuation de recréer une session. |
| Retrait simultané de clés ou récupération | Verrouiller le compte avant de compter les clés utilisables. Ne jamais retirer la dernière clé privilégiée. Une demande de récupération seule n’a aucun effet sur les droits. Sans procédure humaine validée, aucun déblocage privilégié par courriel. |

## Vérification et retour arrière

`make docs` valide les schémas, les échanges synthétiques, les refus de format et
l’absence des opérations en conception dans le routeur et le contrat servi.
`make check coverage-all` rejoue aussi les contrôles Go, de sécurité et de
restauration des fondations. La PR 1 ne modifie aucun comportement persistant.
Son retour arrière consiste à retirer le document de conception et ses tests.

Lors de chaque transfert, tester la base vierge, la montée depuis la version
précédente, le rejeu de Goose, les accès des deux rôles et les conflits avec
des connexions indépendantes. Les [risques à éprouver](security/menaces.md#iam-en-conception)
ne sont pas couverts par la seule validation JSON. Redéployer un binaire
compatible doit conserver les révocations et le refus par défaut.
