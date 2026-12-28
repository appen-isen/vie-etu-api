# 0009 — RBAC contextualisé

**Statut : proposée, en attente de validation du mainteneur et du métier.**

## Contexte

Le référentiel des rôles Studysen prévoit qu'un étudiant cumule des responsabilités (clubs, BDE, promotion, modération, élections), chacune limitée à son périmètre, dans le temps, et révocable. Jusqu'ici, l'API ne connaissait que quatre rôles de club, contrôlés par des listes codées en dur dans chaque module.

## Options

- **Rôles globaux sur le compte.** Simple, mais un rôle « président » serait valable partout : contraire à l'isolement par club.
- **Table générique `(utilisateur, rôle, périmètre polymorphe)`.** Flexible, mais le périmètre perd ses clés étrangères et toutes les règles migrent vers une couche abstraite sans consommateur pour la plupart des rôles.
- **Rôles portés par la relation de périmètre, matrice de permissions en code.** Retenu : le rôle reste sur `club_members` (clé étrangère vers le club), une matrice rôle → permissions nommées (`club.memberships.review`…) est la seule source des droits, et chaque route vérifie une permission plutôt qu'une liste de rôles.

## Décision

- Le BDE est un club de type `bde`, unique par campus, avec les mêmes rôles de bureau sauf `activity_manager`. Il n'obtient aucun droit sur les autres clubs ni sur les heures des autres clubs.
- Les rôles de bureau sont `president`, `vice_president`, `secretary`, `treasurer`, `communication_manager`, `event_manager`, `activity_manager` et `member`. L'ancien `manager` devient `activity_manager` par migration.
- Un mandat peut avoir une échéance. Le rôle effectif est calculé dans la requête qui le lit (`effectiveRole`) : un mandat échu ne confère plus aucun droit, sans tâche planifiée.
- Le mandat global (`platform_admins`), les agents scolaires (`school_agents`) et les délégations de prévalidation (`hour_validators`) restent des relations dédiées : elles ont des règles propres (unicité, campus, séparation des revues).
- Les rôles de modération et de promotion sont des relations à leur périmètre (`scoped_roles` : campus ou promotion, avec clé étrangère), attribuées par l'administrateur global, à échéance et révocables ; ils sont consommés par le [réseau social](../social.md). Les rôles d'élection suivront la même forme ; candidat et électeur seront des statuts propres à une élection.

## Conséquences

- Changer les droits d'un rôle revient à modifier une ligne de la matrice, testée en intégration.
- `GET /v1/me/roles` expose des permissions nommées, stables pour le client mobile.
- Le contrat évolue : valeurs de `ClubRole`, champ `kind` des clubs, `permissions` au lieu de drapeaux booléens.

## Retour arrière

La migration 00009 refuse son retour dès qu'un nouveau rôle, une échéance, un BDE ou un campus créé par l'API existe. Sinon, elle restaure `manager`.
