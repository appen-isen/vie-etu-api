# 0005 — Identité Studysen et authentification sans mot de passe

**Décision et plan validés par le mainteneur le 27 décembre 2026 pour le pilote isolé.**
Le dépôt mobile reste hors du périmètre de cette intervention. Les contrats et les
tables ci-dessous décrivent une cible. Aucun mécanisme IAM n’est disponible dans
les fondations. La démonstration utilise exclusivement des identités, domaines,
attestations et destinataires fictifs. Aucun envoi vers l’ISEN.

Accès direct au [plan en six PR](#plan-en-six-pr) et aux
[arbitrages avant implémentation](#arbitrages-avant-implémentation).
La PR 1 précise [les contraintes et les transactions](../iam.md)
et propose un [document OpenAPI IAM non servi](../../api/iam.draft.json).

## Contexte et décision

Les [ADR 0001](0001-architecture.md), [0002](0002-postgresql.md),
[0003](0003-openapi.md) et [0004](0004-environnements.md) fixent le monolithe Go,
PostgreSQL 16, les migrations Goose, OpenAPI 3.1 et l’isolation de la démonstration.
La migration 00001 crée le schéma. Les seules opérations publiques documentées
sont les sondes. Le journal HTTP permet de corréler une requête avec une erreur.
Une décision d’habilitation exige en plus un historique métier restreint.

Conserver trois décisions indépendantes.

1. **Authentification.** Une Passkey vérifiée par le serveur identifie le compte.
   Pour un étudiant ordinaire, un lien ou un code envoyé dans le même courriel
   prouve la maîtrise de la boîte. Ces deux possibilités partagent un seul facteur.
2. **Appartenance.** Seule une attestation valide rattache le compte à une
   personne, un campus et une promotion. Sa source réelle reste à définir avec
   les responsables compétents. Microsoft SSO et WebAurion sont exclus.
3. **Autorisation.** L’API vérifie à chaque opération le compte, la session, la
   preuve requise, l’habilitation, la ressource et son état. Tout droit absent
   est refusé. Un profil complet ne confère aucun privilège.

Réutiliser `net/http`, `pgx`, le pool, les délais, la configuration explicite,
`slog`, `X-Request-ID` et les tests externes. Le module `internal/identity`
porterait les décisions de connexion, session et habilitation. Le domaine
propriétaire d’une ressource resterait responsable de ses transitions. Aucune
table de club, d’heures ou d’élection avant son premier usage.

### Options auto-hébergeables

| Option | Ce que l’on réutilise | Compromis pour Studysen |
| --- | --- | --- |
| [Supabase Auth](https://supabase.com/docs/guides/auth/auth-email-passwordless) | [Modèles de courriel avec code et lien](https://supabase.com/docs/guides/auth/auth-email-templates), [Passkeys auto-hébergées](https://supabase.com/docs/guides/self-hosting/self-hosted-passkeys) | Candidat proche. Le modèle seul ne démontre ni deux secrets indépendants à expirations distinctes, ni la consommation commune. Ses [sessions avec JWT](https://supabase.com/docs/guides/auth/sessions) demandent une adaptation au contrat opaque. |
| [Ory Kratos](https://www.ory.com/docs/kratos/concepts/credentials) | Identités, codes par courriel, Passkeys et parcours en libre-service | Service, schéma et mises à jour supplémentaires. À évaluer si l’on délègue le cycle des identités. Le scénario exact de double preuve à usage unique reste à démontrer. |
| [Keycloak](https://www.keycloak.org/docs/latest/server_admin/) | WebAuthn, authentification renforcée, sessions et fédération | Pertinent en cas de futur fournisseur partagé. Il faudrait qualifier le parcours courriel spécifique et la gestion des sessions mobiles. Aucun SSO disponible aujourd’hui. |
| **Go et PostgreSQL dans le monolithe** | [go-webauthn/webauthn](https://github.com/go-webauthn/webauthn), [crypto/rand](https://pkg.go.dev/crypto/rand), SHA-256, HMAC, SMTP et transactions SQL | Permet une transaction unique entre preuve, compte et audit. L’équipe porte le coût des limites de débit, de la récupération, des sessions et de leur revue de sécurité. |

**Décision.** Retenir Go et PostgreSQL pour le pilote isolé. Confier le
protocole WebAuthn à la bibliothèque, sans implémenter de vérificateur de
signature, de format d’attestation ou de chiffrement propriétaire. Épingler les
versions au premier usage après vérification de compatibilité et de sécurité.
Réexaminer le choix si une solution existante satisfait les tests de concurrence
et de récupération sans extension spécifique, si la DSI fournit une solution
approuvée ou si l’équipe ne peut assurer cette maintenance.

La première preuve de faisabilité sera une course entre le lien et le code du
même courriel sur PostgreSQL jetable. Une seule transaction doit aboutir. La
seconde sera une connexion WebAuthn sur les deux plateformes avec vérification
de l’utilisateur. En cas d’échec, conserver le schéma additif et révoquer les
preuves et les sessions émises avant de revenir au binaire compatible.

---

**Annexes de conception.** [Menaces](#frontières-et-menaces) ·
[Parcours](#parcours-et-invariants) · [Données](#modèle-de-données) ·
[Permissions](#matrice-des-permissions) · [API](#contrats-http-proposés) ·
[Mobile et exploitation](#contrat-mobile-et-exploitation) ·
[Recette](#récits-utilisateur-et-recette) · [Tests](#stratégie-de-vérification)

## Frontières et menaces

Le client, les liens entrants, les en-têtes réseau et les valeurs déclarées
sont non fiables. L’API contrôle l’accès à PostgreSQL. Le relais SMTP et la
boîte destinataire voient les preuves en clair. Le système natif gère les clés
privées. Les exploitants de la base, de l’audit et de la messagerie ont des
accès distincts. Compléter [l’analyse des fondations](../security/menaces.md)
à chaque changement de frontière.

| Actif et scénario | Impact | Protection et preuve attendue |
| --- | --- | --- |
| Boîte compromise, ancienne adresse réattribuée, alias | Usurpation ou doublon | Preuve scolaire indépendante, expiration et retrait. Un nouvel occupant ne récupère pas automatiquement les données de l’ancien. Bloquer les cas ambigus jusqu’à vérification. |
| Demandes en série ou comparaison des réponses | Énumération, harcèlement par courriel | Même réponse publique et traitement comparable par état du compte. Quotas partagés par adresse, IP et contexte. Mesurer aussi les délais et le volume SMTP. |
| Scanner, lien transféré, changement de destinataire ou redirection | Connexion non voulue | Domaine fixe, confirmation explicite, preuve du contexte initial. Tester GET, HEAD, ouverture dans un autre contexte, lien modifié et paramètre de redirection. Aucun ne crée de session. |
| Deux validations ou renvois concurrents | Double session, remise à zéro des essais | Verrou commun en base, ancien challenge invalidé, échecs persistés. En concurrence, au plus une validation et une autorisation de finalisation. |
| Mauvaise origine, clé d’un tiers ou assertion rejouée | Usurpation | Validation WebAuthn complète, liaison au compte et au but, usage unique. Tester une origine étrangère, un RP ID incorrect, l’absence de vérification utilisateur et le rejeu. |
| Vol d’un jeton ou restauration d’une sauvegarde ancienne | Retour d’une session révoquée | Rotation, historique des empreintes et révocation de la famille. Après reprise, invalider sessions et challenges avant réouverture et réconcilier suspensions, clés et habilitations. |
| Récupération par e-mail ou élévation de rôle | Prise de contrôle de l’administration | Interdire l’enrôlement privilégié par courriel seul, y compris via une session antérieure à la promotion. Tester perte de toutes les clés et transfert concurrent. |
| Identifiant substitué dans un chemin, une liste ou un export | Fuite intercampus ou interclub | Restreindre les requêtes SQL à l’audience autorisée, vérifier de nouveau au changement d’état. Tester détail, pagination, compteurs, jointures et écritures. |
| Logs, télémétrie, sauvegardes ou mode démo mal isolés | Fuite de secrets, accès réel | Canaris dans les corps, liens et en-têtes. Contrôler leur absence des traces. Refuser toute configuration de test dans le binaire standard de production. |

Le [NIST SP 800-63B](https://pages.nist.gov/800-63-4/sp800-63b.html) exclut le
courriel des authentificateurs hors bande de son référentiel. Le risque de
compromission et d’hameçonnage du parcours étudiant reste à accepter avant tout
usage réel. Aucune revendication de conformité ou d’authentification forte par OTP.

## Parcours et invariants

### Courriel, inscription et appartenance

1. Le client crée un secret de contexte aléatoire et transmet son empreinte.
   L’API accepte une adresse unique, bornée, sans nom affiché ni caractère de
   contrôle. Comparer le domaine normalisé entier à une liste explicite.
   Ne pas déduire d’équivalence entre alias, points ou variantes de la partie
   locale sans politique validée. Limiter aussi les requêtes qui créent un
   nouveau contexte. Utiliser l’adresse de la connexion directe et ne tenir
   compte des en-têtes de transfert que derrière un relais approuvé.
2. Pour un domaine admis, répondre de manière uniforme. Produire deux secrets
   indépendants pour un même challenge. Le lien contient au moins 32 octets
   aléatoires encodés en base64url, avec seulement SHA-256 en base. Le code est
   un tirage uniforme entre 0 et 999999 formaté sur six chiffres, zéros compris.
   Conserver uniquement un HMAC-SHA-256 du code lié au but et à l’identifiant
   du challenge, avec clé serveur versionnée distincte de celle des adresses.
   Comparer les preuves en temps constant. Ne jamais dériver le lien du code.
3. Sérialiser émission et renvoi pour la même destination et le même usage.
   Persister l’invalidation précédente avant tout nouvel envoi. Un renvoi
   accepté remplace les deux preuves. Conserver les quotas au-delà du renvoi.
   Émettre un seul courriel après commit, hors transaction SQL, avec délai
   borné. Aucun secret brut en file persistante. En cas d’échec, invalider
   le challenge concerné, compter l’erreur et permettre un nouveau départ
   après temporisation. Une panne entre commit et envoi impose un renvoi.
4. Construire le lien depuis une origine HTTPS configurée et un chemin fixe,
   sans destination paramétrable ni usage de l’en-tête Host. Proposer le
   fragment pour la preuve afin de la garder hors des requêtes HTTP initiales.
   Vérifier sa conservation sur les clients de messagerie visés. Sans fragment
   utilisable, proposer la saisie du code sur l’appareil initiateur.
   GET et HEAD restent inertes, y compris lors de prévisualisations. Aucune
   redirection automatique. Après confirmation explicite seulement, le client
   envoie la preuve et le secret de contexte dans le corps d’un POST TLS.
   Rejeter les contextes absents ou discordants sans ouvrir de session.
   Désactiver suivi des clics, traces de navigation sensibles et contenus tiers.
5. Verrouiller le challenge, lire l’heure de référence après acquisition,
   vérifier contexte, état, expiration propre à la méthode et tentatives.
   Un échec OTP doit être validé en base, même si HTTP répond par un refus.
   Proposition après cinq échecs, fermer tout le challenge. À cinq minutes
   sans épuisement des essais, le lien reste utilisable jusqu’à dix minutes.
   Un succès invalide immédiatement les deux preuves dans la transaction qui
   retrouve ou crée le compte unique, contrôle la suspension, enregistre
   l’événement et délivre une continuation à usage limité. Aucun secret rendu
   avant confirmation du commit.
6. La continuation est un secret opaque aléatoire de 256 bits dont seule
   l’empreinte est conservée. Elle est liée au compte, au contexte et à la
   méthode vérifiée. Elle permet de compléter le pseudonyme, de proposer une
   première Passkey et de finaliser une seule session. Elle n’ouvre aucune
   ressource étudiante. Une attestation fictive indépendante, provisionnée
   hors de l’API publique, établit l’appartenance. À défaut, seuls le profil
   personnel et la sécurité du compte restent accessibles. Une preuve retirée
   ou expirée coupe les droits correspondants. Aucune fusion automatique.

La liste de domaines, les règles de réattribution, la source de l’attestation,
sa validité et son renouvellement nécessitent une décision institutionnelle.
En démonstration, utiliser par exemple `campus.example.test` et un jeu isolé.
Ne demander ni mot de passe, ni identifiant de connexion ISEN/Microsoft,
ni cookie, ni dossier scolaire. Tout usage futur d’une adresse réelle comme
destination de courriel est soumis à validation explicite.

### Passkeys et récupération

Proposer en priorité une Passkey découvrable aux connexions suivantes.
Émettre un challenge aléatoire éphémère à usage unique pour chaque opération.
Lier l’enregistrement au compte récemment vérifié, et le renforcement à la
session et à l’action visée. Vérifier type de cérémonie, challenge, origine
exacte autorisée, RP ID, présence et vérification de l’utilisateur (UV),
identifiant de clé et liaison au compte. Pour une assertion, vérifier également
signature et correspondance du user handle opaque. Consommer atomiquement la
cérémonie avec l’effet attendu. Recontrôler l’état de la clé au commit.

Accepter plusieurs clés et les clés synchronisées. Garder les indicateurs de
sauvegarde nécessaires. Un compteur nul ou non croissant est à interpréter
selon l’authentificateur, sans exclusion systématique des clés synchronisées.
La biométrie locale seule ne fournit aucune assertion au serveur.
Référence [WebAuthn, enregistrement et authentification](https://www.w3.org/TR/webauthn-3/#sctn-rp-operations).

- **Compte ordinaire.** Première clé après preuve récente. Si une clé existe,
  demander son utilisation pour ajouter ou retirer une clé. En cas de perte
  totale, prévoir une récupération distincte avec nouvelle vérification
  indépendante, notification, invalidation des anciennes clés et sessions,
  puis réenrôlement. Les connexions ordinaires par courriel ne remplacent
  pas cette procédure.
- **Compte privilégié.** Avant attribution, contrôler nominativement les clés
  déjà liées et l’identité, exiger une Passkey UV et invalider les sessions,
  continuations et challenges antérieurs par changement de version de sécurité.
  Interdire la suppression de la dernière clé et toute connexion
  ou récupération par courriel seul. Prévoir une clé de secours. En cas de
  perte totale, geler les droits, révoquer les sessions et organiser une
  vérification indépendante à deux personnes habilitées, à valider. Restaurer
  les privilèges après nouvel enrôlement UV audité. Tant que le circuit ne
  l’est pas, garder le compte bloqué. Aucun compte de secours partagé.

### Sessions et audit

Émettre une paire de secrets opaques indépendants de 256 bits par session.
Garder leurs empreintes côté serveur. Un jeton d’accès ne sert jamais de
jeton de renouvellement. Lire l’état de session et du compte côté serveur à
chaque requête. Toute écriture sensible revalide les droits et la suspension
dans la même transaction, avec un ordre de verrouillage constant.

Renouveler les deux secrets sous verrou. Marquer l’ancienne génération comme
consommée et conserver son empreinte jusqu’à la fin de la famille. La réutilisation
avérée d’un ancien jeton révoque toute la famille et déclenche un événement.
Un jeton inconnu ne doit pas permettre de révoquer la session d’un tiers.
Le client sérialise les renouvellements. Une réponse perdue peut imposer une
nouvelle connexion. Un renouvellement ne prolonge ni l’échéance absolue ni la
fraîcheur de l’authentification. Voir [RFC 9700, § 4.14](https://datatracker.ietf.org/doc/html/rfc9700#section-4.14)
et [OWASP, gestion des sessions](https://cheatsheetseries.owasp.org/cheatsheets/Session_Management_Cheat_Sheet.html).

| Paramètre | Valeur | Statut |
| --- | --- | --- |
| Lien, OTP, tentatives OTP | 10 min, 5 min, 5 essais | Demande, durées configurables |
| Délai de renvoi | 60 s | Proposition configurable, quotas globaux à calibrer |
| Cérémonie WebAuthn, continuation, preuve récente | 2 min, 5 min, 5 min | Hypothèses à éprouver |
| Jeton d’accès, inactivité, durée absolue | 10 min, 30 jours, 90 jours | Implémentées pour l’application mobile ([sessions.md](../sessions.md)), à valider ; hypothèse initiale 7 et 30 jours |
| Inactivité et durée absolue des comptes privilégiés | 15 min, 8 h | Proposition plus restrictive |

Une preuve renforcée pour une opération sensible est liée à l’action, à sa
cible et à la session. La consommer avec l’écriture, sans donner un droit
général à tous les détenteurs d’un ancien jeton. Lors du renouvellement,
ne jamais transférer une autorisation d’action à une autre session.

Sur suspension, révoquer sessions et continuations, invalider les challenges
liés au compte et empêcher toute émission concurrente. La réactivation exige
une nouvelle authentification. Sur déconnexion globale, empêcher aussi une
continuation antérieure de recréer une session. Écrire les événements sensibles
avec l’effet métier dans la transaction. Consigner séparément les refus sans
révéler les entrées. L’API peut ajouter à l’audit, jamais le modifier ou
l’effacer. La lecture exige un accès distinct et audité.

## Modèle de données

Modèle logique cible dans le schéma `studysen`. Créer chaque relation seulement
avec son premier consommateur. Identifiants opaques, dates UTC en `timestamptz`,
clés étrangères et contraintes d’état. Les données d’authentification restent
hors des réponses de profil. Aucun mot de passe, contenu de courriel, clé privée
ou donnée biométrique dans PostgreSQL.

| Relation | Données et invariants à imposer |
| --- | --- |
| `users` | Identifiant stable servant aussi de user handle WebAuthn, état du compte, empreinte HMAC unique de l’adresse normalisée, date de vérification, pseudonyme normalisé unique lorsqu’il est renseigné, date de suspension et version de sécurité. Une suspension ne libère pas l’adresse. |
| `student_identities` | Utilisateur, source et référence opaque stable de la personne, campus, promotion, vérification, début, fin et retrait. Unicité de la personne par source, aucun rattachement concurrent à deux utilisateurs. Une affiliation courante par étudiant pour le pilote. Cohérence campus/promotion par clé étrangère composée. |
| `campuses`, `promotions` | Référentiels fictifs minimaux au premier contrôle d’affiliation. Campus porté par la promotion. Pas de valeur autodéclarée faisant autorité. |
| `auth_challenges` | But, état, cible pseudonymisée ou utilisateur selon le but, contexte, empreintes, version de clé, expirations, essais entre 0 et 5, émission, invalidation et consommation. Une seule demande e-mail ouverte par cible et but via index unique partiel. Pour WebAuthn, contexte de cérémonie de la bibliothèque, jamais une preuve e-mail. Pour la continuation, empreinte, compte et version de sécurité. Contraintes par type. |
| `auth_rate_limits` | Clé pseudonymisée par dimension et fenêtre, compteur et échéance. Incrément atomique partagé entre processus. Purge bornée. Aucun stockage d’IP brute à des fins d’affichage. |
| `passkey_credentials` | Utilisateur, identifiant de credential unique, clé publique, compteur, indicateurs de sauvegarde, libellé borné, création, dernière utilisation et révocation. Une clé révoquée est inutilisable. |
| `sessions` | Une famille par connexion. Utilisateur, empreinte unique de l’accès actif, version de sécurité, méthode et instant de dernière authentification, UV vérifiée, échéances d’accès, d’inactivité et absolue, révocation et raison codifiée. |
| `session_refresh_tokens` | Session, génération, empreinte unique, émission et consommation. Une seule génération courante par session. L’historique sert à détecter les rejeux après plusieurs rotations. |
| `security_audit_events` | Instant, acteur ou événement anonyme, action, cible opaque, périmètre, résultat, raison codifiée et identifiant de requête. Pas de contenu libre, d’adresse ou de preuve. |
| Habilitations et délégations | À introduire avec le premier droit consommé. Bénéficiaire, permission fermée, périmètre référencé, auteur, début, fin, retrait, mandat source. Une délégation ne dépasse ni la portée ni la validité du mandat source. Aucun identifiant de périmètre sans clé étrangère. |

Une contrainte d’unicité sur l’adresse empêche les doubles créations pour cette
adresse. Seule une référence stable de personne peut rapprocher plusieurs
adresses. L’absence de source fiable bloque cette garantie en conditions réelles.
L’adresse en clair n’est requise que pendant la demande d’envoi. La clé de
recherche HMAC doit être sauvegardée séparément. Prévoir lecture avec les
versions actives et migration contrôlée à la vérification suivante, sans
création concurrente sous deux versions. Perte de cette clé ou adresse
réattribuée imposent une procédure de rapprochement à valider. Sans garantie
sur la réattribution, bloquer en situation réelle le rattachement par courriel
seul à un compte existant. Ne pas réactiver automatiquement ses anciens droits.

## Matrice des permissions

La portée est déterminée par les relations persistées. Filtrer avant pagination
et calcul des totaux. Vérifier la validité du mandat source même en présence
d’un jeton encore valide. Une Passkey récente avec UV est nécessaire pour les
opérations administratives sensibles. Elle ne crée aucune permission.
Voir [OWASP, autorisation](https://cheatsheetseries.owasp.org/cheatsheets/Authorization_Cheat_Sheet.html).

| Acteur | Actions autorisées dans sa portée | Limites |
| --- | --- | --- |
| Visiteur | Demander une preuve, démarrer une connexion, consulter les sondes | Aucune lecture de profil, d’existence de compte ou d’annuaire |
| Compte vérifié sans attestation active | Profil personnel minimal, gestion de ses sessions et clés selon le niveau requis | Aucun droit étudiant |
| Étudiant attesté | Gérer son profil, consulter les ressources ouvertes à son campus, demander une adhésion lorsque disponible | Ne fixe ni campus, ni promotion, ni rôle. Visibilités privées respectées |
| Délégué de promotion | Actions explicitement habilitées pour sa promotion, par exemple une annonce officielle après validation de cette règle | Aucun droit sur les autres promotions ou les heures |
| Adhérent | Ressources réservées à ses adhésions actives | Une candidature ne donne aucun droit de membre |
| Responsable ou vice-président | Actions expressément déléguées dans le club, notamment prévalidation si mandat valide | Aucun droit implicite de président, aucune sous-délégation par défaut |
| Président de club | Gérer fiche, équipe et adhésions de son club, prévalider dans son périmètre | Ne s’accorde aucun droit scolaire ou global |
| Agent scolaire habilité | Décision finale sur les dossiers expressément confiés | Aucun pouvoir de gouvernance globale ou de validation de ses propres heures |
| Responsable électoral | Opérations habilitées pour une campagne autorisée sur son campus | Aucun accès au lien entre votant et bulletin. Aucune élection réelle dans ce périmètre |
| Président APPEN | Seul administrateur global nominatif. Décider de l’intégration des clubs et des opérations de plateforme approuvées | Aucune approbation scolaire, lecture générale des données privées ou attribution autonome de droits métier |

La présidence APPEN est la source unique du rôle global. Transfert explicite,
atomique, avec contrôle du successeur, preuve UV et audit de l’ancien et du
nouveau titulaire. Une contrainte garantit au plus un mandat actif. Le premier
mandat et la perte d’accès du président nécessitent un circuit humain validé.
Interdire partout l’auto-validation des heures, y compris au BDE et en cas de
cumul de rôles. Une intervention sur les comptes ou une attribution de mandat
exige une autorité identifiée et validée avant exposition de la route.

## Contrats HTTP proposés

Préfixe proposé `/v1`. Écrire les opérations retenues dans
[`api/openapi.json`](../../api/openapi.json) avant les handlers de chaque PR.
Ce tableau ne modifie pas le contrat en vigueur. Conserver `GET /live` et
`GET /health` avec leurs dépendances et délais actuels. Utiliser des corps
JSON stricts et bornés, `Cache-Control: no-store`, `X-Request-ID`, TLS et un
jeton opaque transmis par `Authorization: Bearer`. Distinguer strictement
la continuation de la session par son usage et les routes autorisées.

| Méthode et chemin après `/v1` | Entrée et autorité | Réponse et effet |
| --- | --- | --- |
| `POST /auth/email/challenges` | Adresse et empreinte de contexte. Le même appel sert au renvoi limité | 202, `challenge_id`, durée OTP, durée lien et délai de renvoi. Réponse indépendante de l’existence du compte |
| `POST /auth/email/verify` | `challenge_id`, secret de contexte et exactement une preuve, `otp` chaîne de six chiffres ou `link_token` après confirmation | 200, continuation courte et étapes restantes pour un compte admissible. Jamais de session administrative par courriel |
| `GET /me`, `PATCH /me` | Continuation ou accès. Seul le pseudonyme est modifiable dans ce périmètre | 200, identifiant, pseudonyme, état de vérification, campus et promotion si attestés. 409 si pseudonyme indisponible |
| `POST /auth/sessions` | Continuation non consommée, profil requis complété | 201, session, jetons opaques et échéances. Une seule finalisation possible |
| `POST /auth/sessions/refresh` | Jeton de renouvellement dans le corps | 200, nouvelle paire. 401 en cas d’expiration, révocation ou rejeu |
| `GET /me/sessions` | Accès personnel | 200, liste bornée avec curseur, identifiant public, dernière activité, échéance et session courante. Aucun secret |
| `DELETE /me/sessions/{id}`, `DELETE /me/sessions` | Propriétaire. Preuve récente pour la déconnexion globale | 204, révocation individuelle ou globale. Effet idempotent, y compris après un nouvel essai authentifié |
| `POST /me/passkeys/registration/options`, `POST /me/passkeys/registration/verify` | Preuve récente, continuation initiale ou session autorisée. Réponse native liée à la cérémonie | 200, options et identifiant de cérémonie, puis 201, métadonnées publiques de la clé |
| `POST /auth/passkeys/options`, `POST /auth/passkeys/verify` | Connexion découvrable sans adresse ou renforcement lié à une session. Assertion native et identifiant de cérémonie | 200, options puis continuation de connexion ou renforcement de la session liée. Aucune élévation de rôle |
| `GET /me/passkeys`, `DELETE /me/passkeys/{id}` | Propriétaire. Réauthentification pour le retrait | 200, liste de métadonnées, ou 204 après retrait. 409 si le retrait viole la politique de secours |
| `POST /auth/recovery-requests` | Demande publique limitée par les mêmes protections que le courriel | 202 générique. Aucun changement de clé, de mandat ou de session sur demande seule |
| `POST /admin/users/{id}/suspensions` | Permission explicite, preuve UV récente, motif codifié, version attendue | 204, blocage et révocation atomiques. 409 en cas de transition obsolète |
| `POST /clubs/{id}/delegations`, `DELETE /clubs/{id}/delegations/{grant_id}` | Titulaire du mandat, UV récente, bénéficiaire, permission et fin bornée pour l’attribution | 201 ou 204. Contrats différés au module Clubs, aucune route anticipée |

Répondre 400 pour un format invalide, 401 générique pour une preuve invalide,
expirée ou rejouée, 403 pour une action interdite ou une preuve récente requise,
404 pour une ressource hors de l’audience, 409 pour un conflit visible, 429 avec
`Retry-After` pour une limite indépendante de l’existence du compte et 503 pour
une dépendance indisponible. Corps d’erreur minimal avec `code` et `request_id`.
Un échec de preuve ne révèle ni la méthode enregistrée ni l’état du compte.
Les opérations de récupération finale, de présidence et de vérification réelle
restent fermées en attendant la définition de leurs autorités et de leurs preuves.

## Contrat mobile et exploitation

- Prévoir dans le dépôt mobile une saisie d’adresse, un champ OTP unique à six
  chiffres compatible avec le collage, une confirmation explicite du lien, la
  connexion et l’enrôlement natifs, puis les listes de clés et de sessions.
  Identifier la session courante. Annoncer les erreurs et la disponibilité du
  renvoi aux lecteurs d’écran sans réciter un compte à rebours chaque seconde.
  Couvrir attente, succès, expiration, refus, annulation et perte de réseau.
  Conserver le design system Studysen, les thèmes clair et sombre et le texte
  agrandi. Ne jamais rejouer hors ligne une action sensible.
- [Expo référence un module Passkeys](https://docs.expo.dev/develop/authentication/).
  Vérifier sa compatibilité avec le SDK et les versions natives du dépôt avant
  sélection. Stocker les secrets persistants dans [Expo SecureStore](https://docs.expo.dev/versions/latest/sdk/securestore/).
  Purger les caches privés et les secrets à la déconnexion et au changement de
  compte. Vérifier la réinstallation iOS et la restauration Android. Si la
  révocation distante échoue, signaler son état au lieu de garantir son succès.
- Domaine Studysen contrôlé, RP ID stable et origines distinctes par environnement.
  Publier, après autorisation, [l’association Apple](https://developer.apple.com/documentation/xcode/supporting-associated-domains)
  avec `applinks` et `webcredentials`, ainsi que les
  [associations Android](https://developer.android.com/identity/credential-manager/prerequisites)
  avec `handle_all_urls` et `get_login_creds`. Vérifier identifiants d’application,
  chemin autorisé et certificats de signature. Contrôler côté serveur les
  [origines Android](https://developer.android.com/identity/passkeys/create-passkeys)
  issues du certificat, sans accepter le certificat de debug en production.
  Les [builds natifs Expo](https://docs.expo.dev/develop/development-builds/faq/)
  sont nécessaires pour éprouver ces associations. Aucun domaine ou identifiant
  réel n’est présumé disponible.
- En développement, utiliser un relais [Mailpit local](https://mailpit.axllent.org/docs/integration/)
  isolé, sans transfert externe, boîte jetable et interface limitée à la boucle
  locale. En exploitation, exiger TLS pour l’API et le relais SMTP avec contrôle
  des certificats, sans repli en clair. Externaliser les clés HMAC et les secrets
  SMTP, prévoir rotation et isolation entre environnements. Valider à l’entrée
  du processus domaines, origines, durées et options incompatibles.
- Pour un futur domaine d’envoi autorisé, recenser les émetteurs et les inclure
  dans un SPF unique, signer en DKIM avec rotation des sélecteurs, aligner le
  domaine visible avec SPF ou DKIM et publier DMARC. Examiner les rapports avant
  de passer de l’observation à la quarantaine puis au rejet. Vérifier sur une
  boîte de recette autorisée les résultats d’authentification et le maintien
  des liens. Voir les [consignes d’envoi](https://support.google.com/mail/answer/81126).
- Mesurer volumes et latences par opération, résultats SMTP, refus, limites,
  échecs UV, rejeux et révocations. Exclure adresses, empreintes, jetons, corps,
  URL brutes, identifiants d’utilisateur et de session des dimensions et traces.
  Alerter sur anomalies de débit et d’envoi. Valider conservation, purge et accès
  des audits et sauvegardes. Une panne SMTP ne doit pas bloquer les Passkeys.

## Récits utilisateur et recette

Chaque critère est à tester. Les résultats des fondations ne le valident pas.

| En tant que… | Je veux… | Critère observable |
| --- | --- | --- |
| Nouvel étudiant | Créer mon compte par courriel | Un message fictif contient les deux preuves. Une seule ouvre la continuation. Le profil incomplet ne permet pas de finaliser. Un compte sans attestation ne voit aucune ressource étudiante. |
| Étudiant sur un nouvel appareil | Saisir un code ou confirmer mon lien | La saisie préserve les zéros initiaux. Un scanner ne consomme rien. Le renvoi invalide les deux preuves précédentes. Une autre installation ne peut pas finaliser la demande initiale. |
| Étudiant équipé de plusieurs appareils | Me connecter avec une clé synchronisée et en retirer une | La clé fonctionne avec une assertion valide et UV. Son retrait la rend inutilisable. Une autre clé autorisée reste fonctionnelle. |
| Titulaire d’un téléphone perdu | Fermer une ou toutes mes sessions | L’accès et le renouvellement ciblés échouent dès la requête suivant le commit. Les autres sessions survivent uniquement à la révocation individuelle. |
| Étudiant ayant perdu ses clés | Retrouver un accès ordinaire | La connexion e-mail reste possible dans sa portée. Le remplacement de toutes les clés requiert le contrôle prévu. Les anciennes preuves ne retrouvent aucun accès. |
| Responsable de deux clubs | Utiliser mes droits dans le bon club | Une délégation dans A ne change aucune réponse dans B. Son retrait prend effet sans nouvelle connexion. Un changement de campus ferme les accès périmés. |
| Président APPEN | Transmettre ma fonction nominativement | Deux transferts concurrents produisent au plus un successeur actif. L’ancien mandat est retiré et les deux identités sont auditées. Aucun droit scolaire n’est ajouté. |
| Opérateur habilité | Suspendre un compte compromis | Suspension, révocation et audit sont atomiques. Une tentative simultanée de renouvellement ne laisse aucun jeton utilisable. La récupération par boîte seule échoue pour un compte privilégié. |

### Stratégie de vérification

1. **Go et HTTP.** Tests tabulaires, horloge contrôlée et limites exactes des
   durées. Domaines voisins, sous-domaines, caractères de contrôle, OTP erronés,
   formats ambigus, permissions et changements d’état. Valider chaque échange
   contre OpenAPI, y compris les refus. Vérifier absence de secrets et réponses
   comparables pour un compte absent, actif, suspendu ou privilégié.
2. **PostgreSQL et SMTP jetables.** Nouvelle base et montée depuis 00001,
   application répétée, échec transactionnel, restauration et droits des rôles.
   Vérifier par l’API Mailpit le contenu des messages sans l’imprimer. Simuler
   retard, rejet et panne SMTP. Contrôler empreintes, audit et contraintes.
3. **Concurrence.** Connexions SQL indépendantes et départ synchronisé pour
   lien contre OTP, deux renvois, six essais, double création, double rotation,
   révocation contre écriture, suspension contre connexion et transfert de rôle.
   Vérifier les lignes persistées, les codes HTTP et les secrets encore utilisables.
   Après rejeu d’une ancienne génération, la paire la plus récente doit échouer.
4. **WebAuthn.** Authentificateur de test avec signatures réelles, enregistrement,
   connexion et renforcement de session. Altérer challenge, signature, origine,
   RP ID, user handle et UV séparément. Tester une clé synchronisée, un compteur
   nul, une clé révoquée, la perte totale et le rejeu après récupération.
5. **Appareils et exploitation.** Sur iPhone et Android physiques avec builds
   signés, tester ouverture à froid et à chaud, scanners, appareil différent,
   refus système, stockage sécurisé, perte réseau après rotation et restauration.
   Vérifier VoiceOver, TalkBack, texte agrandi et les deux thèmes. Les associations
   HTTPS, certificats, DNS et la délivrabilité exigent un environnement dédié
   autorisé. Aucun envoi réel ou test sur une infrastructure institutionnelle.

## Plan en six PR

**Prérequis de revue des fondations.** Protéger les fichiers locaux et l’index
Git. Neutraliser les surcharges Compose incohérentes et préciser les champs
Adminer. Isoler le cycle `up-to 1`, `down`, `up-to 1` avant la montée à jour.
Rétablir les droits par base et le `search_path` sur la cible restaurée, puis
tester avec les rôles API et migrateur. Aucune migration 00002 avant ces preuves.

| PR et périmètre prévu | Risque principal et condition de livraison | Retour arrière |
| --- | --- | --- |
| 1. Architecture et modèle, `docs/adr`, `docs/security`, conception OpenAPI | Décisions validées, invariants et scénarios de refus relus. Définir les migrations logiques, différer le SQL jusqu’à chaque premier usage | Réviser la proposition, aucun état persistant |
| 2. Défi e-mail et inscription, `internal/identity`, `internal/httpapi`, `internal/config`, `api`, `migrations`, Compose et tests | Une preuve par demande, échecs limités, création concurrente unique, profil restreint et audit vérifiés sur Mailpit et PostgreSQL. Pas d’accès métier | Arrêter l’émission, invalider challenges et continuations, reprendre le binaire précédent |
| 3. Sessions et suspension, `internal/identity`, routeur, SQL et contrats | Rotation, révocation, profil, attestation fictive isolée et refus intercampus prouvés. Aucune opération privilégiée exposée avant UV | Révoquer les familles, bloquer les routes protégées puis revenir au binaire compatible |
| 4. Intégration mobile distincte, dépôt Studysen après accord sur le périmètre | Inscription, OTP, lien, stockage et déconnexion testés sur les deux plateformes. Vérifier la faisabilité native WebAuthn avant de fixer le module | Revenir au client compatible et révoquer ses sessions si nécessaire |
| 5. Passkeys, récupération et renforcement, API et changement mobile coordonné | Vérification WebAuthn et récupération éprouvées, régression de privilèges impossible par courriel. Circuits humains validés avant leur ouverture | Suspendre les actions privilégiées et l’enrôlement, conserver les clés. Aucun repli administrateur vers l’e-mail |
| 6. Exploitation et recette, `tests/integration`, CI, documentation et configuration | Revue indépendante, tests E2E, alertes, sauvegarde et exercice de reprise. Les preuves sur appareils et en environnement externe conditionnent la livraison réelle | Fermer les accès concernés, revenir aux versions compatibles, vérifier les révocations avant réouverture |

Dans chaque PR, écrire les contrats puis les tests de refus et de régression,
limiter les privilèges SQL par table et conserver les migrations déjà appliquées.
Exécuter les contrôles Go existants via `make check coverage-all` et examiner
la couverture des branches critiques. Ajouter les contrôles mobiles du dépôt
concerné à chaque changement natif. Aucun report des contrôles de sécurité à
la seule PR 6. Une régression ne doit jamais rouvrir une route sans contrôle.

En incident, restreindre le trafic, révoquer dans une transaction la session,
le compte ou toutes les familles concernées et invalider les preuves en cours.
Renouveler les secrets compromis, vérifier le refus d’un accès et d’un
renouvellement antérieurs puis consigner la reprise. Restaurer d’abord sur une
base isolée et vérifier données, droits, suspensions, mandats et clés retirées.
Si les décisions postérieures à la sauvegarde ne sont pas réconciliables,
maintenir les accès bloqués jusqu’à nouvelle vérification. Aucun effacement
automatique ni retour destructif de schéma.

## Arbitrages avant implémentation

- Le choix Go, bibliothèque WebAuthn et PostgreSQL, le contrat de continuation
  et le plan en six PR sont retenus pour le pilote. Les durées proposées et
  la politique de rejeu devront être éprouvées en recette.
- Identifier qui vérifie les affiliations, suspend les comptes, approuve la
  récupération, contrôle le premier mandat APPEN et les transferts. En
  attendant, seules les attestations fictives sont permises.
- Avant tout usage réel, valider le traitement des adresses, les règles de
  réattribution, la conservation, les obligations d’exploitation, le domaine
  HTTPS, le RP ID, les identifiants natifs et le relais SMTP. Le présent ADR
  n’autorise ni le déploiement, ni l’envoi de courriels réels.
