# Rôles et permissions

Ce document indique qui fait quoi. Le modèle est un RBAC contextualisé ([ADR 0009](adr/0009-rbac-contextualise.md)) : un étudiant cumule des rôles, chacun limité à son périmètre (un club, le BDE, un campus). Chaque droit est recalculé par le serveur, à chaque requête, depuis les relations en base, jamais depuis un rôle envoyé par le client. `GET /v1/me/roles` expose les mêmes permissions à l'application, uniquement pour adapter l'interface.

## Rôles

| Rôle | Comment on l'obtient | Où il est stocké |
| --- | --- | --- |
| Compte vérifié | Preuve e-mail puis session | `users`, `sessions` |
| Étudiant attesté | Affiliation approuvée par l'opérateur (`review_affiliation`) | `student_identities` |
| Membre d'un club ou du BDE | Candidature acceptée par le club | `club_members.role = member` |
| Rôle de bureau (vice-président, secrétaire, trésorier, responsables) | Attribué par le président, avec une échéance facultative | `club_members.role`, `mandate_ends_at` |
| Président de club | Demandeur d'une intégration acceptée, puis transmission | `club_members.role = president` |
| Valideur délégué | Délégation par le président du club, révocable | `hour_validators` |
| Agent scolaire | Habilitation par campus, provisionnée par l'opérateur | `school_agents` |
| Administrateur global APPEN | Mandat unique et nominatif : premier mandat par l'opérateur, puis transfert | `platform_admins` |

Les rôles sont **indépendants par club** : être président du club A ne donne aucun droit dans le club B. Aucun rôle de club ne donne de droit scolaire, et inversement.

## Rôles de bureau et permissions

Les identifiants de l'API sont en minuscules, comme le reste du contrat. Le tableau donne leur correspondance avec le référentiel des rôles Studysen. Les rôles sont identiques pour un club et pour le BDE, à l'exception du responsable d'activité, qui n'existe qu'en club.

| API | Référentiel | Permissions actuelles |
| --- | --- | --- |
| `president` | `CLUB_PRESIDENT`, `BDE_PRESIDENT` | `club.profile.manage`, `club.team.manage`, `club.members.view`, `club.memberships.review`, `club.missions.assign`, `club.hours.delegate`, `club.hours.prevalidate`, `club.posts.publish` |
| `vice_president` | `CLUB_VICE_PRESIDENT`, `BDE_VICE_PRESIDENT` | `club.members.view`, `club.memberships.review`, `club.missions.assign` |
| `secretary` | `CLUB_SECRETARY`, `BDE_SECRETARY` | `club.members.view`, `club.memberships.review` |
| `treasurer` | `CLUB_TREASURER`, `BDE_TREASURER` | `club.members.view` (pas de module financier) |
| `communication_manager` | `CLUB_COMMUNICATION_MANAGER`, `BDE_COMMUNICATION_MANAGER` | `club.members.view`, `club.posts.publish` |
| `event_manager` | `CLUB_EVENT_MANAGER`, `BDE_EVENT_MANAGER` | `club.members.view` (événements à venir) |
| `activity_manager` | `CLUB_ACTIVITY_MANAGER` | `club.members.view`, `club.missions.assign` |
| `member` | `CLUB_MEMBER`, `BDE_MEMBER` | aucune |

- `club.hours.prevalidate` revient au président et aux membres qu'il délègue explicitement (`hour_validators`) ; elle ne découle d'aucun autre rôle. Un vice-président délégué l'obtient en plus de ses permissions.
- Un **mandat de bureau** peut avoir une échéance (`mandate_ends_at`, au plus deux ans). Passé ce délai, la personne redevient automatiquement `member`, sans traitement différé. La présidence n'expire pas : elle se transmet. Toute responsabilité reste révocable par le président.
- L'équipe officielle affichée sur la fiche regroupe tous les rôles de bureau en cours de mandat.
- Cette matrice est une **hypothèse du pilote** (notamment : le secrétaire traite les candidatures, le responsable d'activité confie les missions). Elle tient dans `internal/clubs/permissions.go` et doit être validée par le métier.

## Qui fait quoi

| Action | Route | Qui | Refus |
| --- | --- | --- | --- |
| Gérer son profil, ses sessions | `/v1/me`, `/v1/me/sessions` | tout compte connecté | `401` |
| Annuaire des étudiants | `GET /v1/students` | étudiant attesté au profil complété | `403 verification_required` |
| Annuaire et fiche des clubs | `GET /v1/clubs` | tout compte connecté | `401` |
| Demander une adhésion | `POST /v1/clubs/{id}/requests` | étudiant attesté | `403 verification_required` |
| Traiter les candidatures | `/v1/clubs/{id}/requests`, `…/decision` | `club.memberships.review` **dans ce club** | `403 club_role_required` |
| Confier une mission | `POST /v1/clubs/{id}/missions` | `club.missions.assign`, à un membre du club | `403 club_role_required` |
| Déclarer ses heures | `POST /v1/missions/{id}/declarations` | l'attributaire, toujours membre du club | `404`, `409 not_member` |
| Prévalider des heures | `POST /v1/hour-declarations/{id}/prevalidation` | président du club ou valideur délégué, jamais sur ses propres heures | `403 validator_required`, `403 self_review_forbidden` |
| Déléguer la prévalidation | `PUT/DELETE /v1/clubs/{id}/hour-validators/{user}` | président du club seulement | `403 president_required` |
| Approuver ou ajuster des heures | `…/approval`, `…/adjustments` | agent scolaire du campus du club, ni déclarant ni valideur du club | `403 school_agent_required`, `403 self_review_forbidden` |
| Consulter ses heures | `GET /v1/me/hours` | le titulaire | — |
| Modifier la fiche du club | `PATCH /v1/clubs/{id}` | président du club | `403 president_required` |
| Lister les membres | `GET /v1/clubs/{id}/members` | `club.members.view` (tout rôle de bureau) | `403 club_role_required` |
| Changer un rôle, retirer un membre | `PUT/DELETE /v1/clubs/{id}/members/{user}` | président, jamais sur lui-même | `403 president_required`, `409 presidency_transfer_required` |
| Transmettre la présidence | `POST /v1/clubs/{id}/presidency` | président authentifié depuis moins de 5 min, vers un membre | `403 reauthentication_required` |
| Quitter un club | `DELETE /v1/me/clubs/{id}` | tout membre, sauf le président | `409 presidency_transfer_required` |
| Réactiver un club | `POST /v1/admin/clubs/{id}/reactivation` | administrateur global, avec motif | `403 global_admin_required` |
| Demander l'intégration d'un club | `POST /v1/club-integrations` | étudiant attesté (campus de son attestation) | `403 verification_required`, `409 club_name_taken` |
| Accepter ou refuser une intégration | `/v1/admin/club-integrations/…` | administrateur global, jamais sur sa propre demande | `403 global_admin_required`, `403 self_review_forbidden` |
| Désactiver un club | `POST /v1/admin/clubs/{id}/deactivation` | administrateur global, avec motif | `403 global_admin_required` |
| Ajouter un campus ou une promotion | `POST /v1/admin/campuses`, `…/{id}/promotions` | administrateur global | `403 global_admin_required`, `409 already_exists` |
| Publier au nom d'un club | `POST /v1/posts` (`author: club`) | `club.posts.publish` | `403 publisher_required` |
| Annonce officielle de promotion | `POST /v1/posts` (`author: promotion`) | délégué ou suppléant actif | `403 publisher_required` |
| Traiter un signalement | `/v1/moderation/reports/…` | modérateur du périmètre, jamais sur son contenu | `403 moderator_required`, `403 self_review_forbidden` |
| Attribuer un rôle de campus ou de promotion | `POST /v1/admin/roles` | administrateur global, jamais pour lui-même | `403 global_admin_required` |
| Transférer le mandat global | `POST /v1/admin/transfer` | administrateur global authentifié depuis moins de 5 min, vers un étudiant attesté | `403 reauthentication_required` |

## Administration globale APPEN

- Un seul mandat actif à la fois, garanti par un index unique en base. Le mandat est nominatif : jamais un compte partagé.
- **Premier mandat** : opération humaine, une seule fois, par le propriétaire du schéma, après vérification de l'identité du président APPEN :

  ```sql
  INSERT INTO studysen.platform_admins (user_id) VALUES ('<compte du président APPEN>');
  ```

- **Changement de présidence** : le président sortant appelle `POST /v1/admin/transfer` peu après s'être connecté. La fin de l'ancien mandat et le début du nouveau se font dans une seule transaction, journalisée. Si le président sortant n'a plus accès à son compte, l'opérateur clôt le mandat en SQL (`ended_at`, `ended_by`) puis en attribue un nouveau. Ce circuit humain reste à valider.
- Une intégration acceptée crée le club sur le campus du demandeur et nomme celui-ci président. L'administrateur n'obtient aucun rôle dans ce club.
- L'administrateur global n'a **aucun** droit sur les adhésions, les heures, les agents scolaires ni les données privées. Toutes ses décisions sont journalisées dans `platform_events`.
- Un club désactivé disparaît de l'annuaire et n'accepte plus ni candidature ni mission. Ses membres et les heures déjà créditées sont conservés.

## Rôles de campus et de promotion

Ils sont attribués par l'administrateur global et consommés par le [réseau social](social.md) :

| API | Référentiel | Permet |
| --- | --- | --- |
| `campus_moderator` | `CAMPUS_MODERATOR` | traiter les signalements des publications de son campus, y compris intercampus |
| `class_moderator` | `CLASS_MODERATOR` | traiter les signalements des publications de sa promotion |
| `class_delegate` | `CLASS_DELEGATE` | publier, modifier et supprimer les annonces officielles de sa promotion |
| `class_deputy` | `CLASS_DEPUTY` | mêmes droits que le délégué |

`club.posts.publish` (président, responsable communication) permet de publier au nom du club ou du BDE.

## Pas encore implémenté

| Rôle | En attente de |
| --- | --- |
| `ELECTION_MANAGER`, `ELECTION_OBSERVER` | Module d'élections, après validation institutionnelle |
| `CANDIDATE`, `VOTER` | Seront des statuts propres à une élection, jamais des rôles du compte |
| Permission `club.events.manage` | Module d'événements |

Autres limites :

- Renommer un club : le nom reste celui accepté par APPEN.
- Passkey obligatoire pour le mandat global (prévue par l'ADR 0005) : aujourd'hui, seule une authentification de moins de 5 minutes est exigée pour le transfert.
- Modifier l'équipe d'un club par l'API : l'opérateur la provisionne en SQL.
- Délégué de promotion, responsable électoral : hors MVP.
- Durées de session renforcées et Passkey pour les comptes privilégiés : voir [sessions.md](sessions.md).
