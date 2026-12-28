# Sessions et connexion mobile

Ce document s'adresse aux développeurs de l'application mobile ; la génération du client est décrite dans [mobile.md](mobile.md). Il décrit comment se connecter une seule fois puis rester connecté, sans mot de passe. Les règles de sécurité viennent de l'[ADR 0005](adr/0005-iam-sans-mot-de-passe.md#sessions-et-audit) ; les opérations sont dans le [contrat OpenAPI](../api/openapi.json), tag `auth`.

## Parcours de connexion

1. L'application génère un **secret de contexte** de 32 octets, aléatoire et propre à l'appareil, et le garde en mémoire. Elle envoie son empreinte SHA-256 : `POST /v1/auth/email/challenges {email, context_hash}`.
2. L'étudiant reçoit un code à six chiffres et un lien. L'application envoie l'un des deux avec le secret de contexte : `POST /v1/auth/email/verify`. Elle obtient une **continuation**, valable 5 minutes.
3. Au premier accès, si `profile_required` vaut `true`, l'application complète le profil : `PATCH /v1/me`, avec `Authorization: Bearer <continuation>` et `X-Studysen-Context: <secret>`.
4. L'application ouvre la session : `POST /v1/auth/sessions`, avec les deux mêmes en-têtes. Elle reçoit une paire de jetons. La continuation est consommée : une preuve e-mail ouvre une seule session.

## Rester connecté

| Jeton | Durée | Usage |
| --- | --- | --- |
| Accès | 10 minutes | `Authorization: Bearer` sur chaque appel |
| Renouvellement | jusqu'à 30 jours sans activité, et au plus 90 jours après la connexion | `POST /v1/auth/sessions/refresh {refresh_token}` |

- Conserver le jeton de renouvellement dans le **Keychain** (iOS) ou le **Keystore / EncryptedSharedPreferences** (Android), jamais dans un stockage en clair.
- Renouveler avant l'échéance `access_expires_at`, ou après un `401` sur un appel métier, puis rejouer l'appel une fois.
- Chaque renouvellement rend une **nouvelle paire** : remplacer les deux jetons de façon atomique.
- **Sérialiser les renouvellements** (un seul en vol par appareil). Présenter un ancien jeton de renouvellement est traité comme un vol : toute la session est révoquée et l'utilisateur doit se reconnecter. Il en va de même si la réponse d'un renouvellement est perdue.
- Une application utilisée au moins une fois par mois reste connectée jusqu'à l'échéance absolue de 90 jours. Ensuite, un nouveau code e-mail suffit.

## Déconnexion et appareils

- `GET /v1/me/sessions` liste les appareils connectés ; `current` désigne celui qui appelle.
- `DELETE /v1/me/sessions/{id}` déconnecte un appareil, y compris l'appareil courant. L'opération est idempotente.
- `DELETE /v1/me/sessions` déconnecte tous les appareils. Elle exige une connexion de moins de 5 minutes (sinon `403 reauthentication_required`) et invalide les continuations en cours.
- La désactivation ou la suppression du compte révoque aussi toutes les sessions.

## Configuration du serveur

L'IAM est active dès que `IAM_EMAIL` est défini :

- `IAM_EMAIL=mailpit` en développement uniquement ;
- `IAM_EMAIL=smtp` en développement ou en production, avec `IAM_SMTP_HOST`, `IAM_SMTP_PORT` (465, TLS implicite), `IAM_SMTP_USER`, `IAM_SMTP_PASSWORD`, `IAM_SMTP_FROM` (obligatoire en production), `IAM_EMAIL_KEY`, `IAM_OTP_KEY` et `IAM_DOMAINS`.
- `IAM_SMTP_CA_FILE` (facultatif, mode `smtp`) : chemin absolu d'un fichier PEM d'autorités qui **remplace** les autorités publiques pour vérifier le relais. Réservé au collecteur de l'instance de développement partagée ; la production ne le définit pas.

En production, `IAM_LINK_ORIGIN` doit être une vraie origine HTTPS, et les domaines `*.example.test` sont refusés au démarrage. Sans `IAM_EMAIL`, aucune route de connexion n'existe : il n'y a pas de connexion de démonstration.

## Hypothèses à valider

- Durées « mobile » : 30 jours d'inactivité et 90 jours au total. Elles allongent les hypothèses initiales de l'ADR 0005 (7 et 30 jours) pour éviter des reconnexions fréquentes.
- Les comptes privilégiés (agents scolaires, présidence APPEN) ont aujourd'hui les mêmes durées. L'ADR propose 15 minutes et 8 heures, avec une Passkey : à décider avant tout usage réel.
- Le courriel prouve la possession d'une boîte, pas le statut d'étudiant. L'attestation reste une opération de l'opérateur.
