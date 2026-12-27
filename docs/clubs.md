# Module Clubs et adhésions

Le module clubs couvre l'annuaire des clubs, leurs fiches et leurs équipes, ainsi que les demandes d'adhésion des étudiants. Il est servi par les routes taguées `clubs` du [contrat OpenAPI](../api/openapi.json).

## Modèle

- **Club** : nom, logo, description, activité, campus. Créé par l'administrateur global APPEN à l'acceptation d'une demande d'intégration ([roles.md](roles.md)). Le président modifie logo, description et activité ; le nom reste celui accepté par APPEN.
- **Type** : `club` ou `bde` ; un seul BDE actif par campus.
- **Équipe** (`club_members`) : `president`, `vice_president`, `secretary`, `treasurer`, `communication_manager`, `event_manager`, `activity_manager` (club seulement) et `member`. Les droits de chaque rôle sont décrits dans [roles.md](roles.md). Un seul président par club, garanti par la base ; un mandat de bureau peut avoir une échéance.
- **Demande** (`membership_requests`) : `pending` → `info_requested` → `accepted` | `refused`, ou `withdrawn` par le titulaire. Une seule demande ouverte par couple club/étudiant (index unique partiel).

## Règles

- Déposer une demande exige un profil complété et une affiliation vérifiée (`onboarding_required`, `verification_required`).
- Une demande n'est pas une adhésion : `accept` crée la ligne `club_members` dans la même transaction que la décision.
- `refuse` et `info` exigent un motif (`note`) ; `info` invite le titulaire à répondre (`PATCH /me/club-requests/{id}`), ce qui repasse la demande en `pending`.
- Le titulaire peut retirer une demande ouverte ; l'historique est conservé.
- La file d'attente et les décisions sont réservées au staff du club concerné (`club_role_required`). Les rôles sont indépendants par club.
- La fiche club expose l'équipe officielle ; les noms ne sont visibles que si le titulaire a activé `show_name`. Le candidat dans la file est projeté selon ses paramètres de visibilité.

## Gestion de l'équipe

- Le président attribue un rôle de bureau, avec une échéance facultative (`PUT /v1/clubs/{id}/members/{user}`), et retire un membre (`DELETE`). Il ne modifie pas son propre rôle.
- La présidence se transmet à un membre (`POST /v1/clubs/{id}/presidency`), avec une connexion de moins de 5 minutes ; le président sortant redevient membre.
- Un membre quitte le club par `DELETE /v1/me/clubs/{id}` ; le président transmet d'abord la présidence.
- Un retrait ou un départ met fin à la délégation de prévalidation, qui ne revient pas si la personne réintègre le club. Missions et heures sont conservées.
- Chaque changement est journalisé dans `club_events` (acteur, membre concerné, ancien et nouveau rôle).
- Un club désactivé n'est plus modifiable ; l'administrateur global peut le réactiver avec un motif, et l'équipe est alors intacte.

## Exploitation locale

`make seed` insère le référentiel fictif (campus, promotion, trois clubs) de façon idempotente. `make purge` purge les défis d'authentification expirés.
