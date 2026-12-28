# Réseau social étudiant

Le second incrément du MVP : publications, commentaires, réactions, signalements et modération. Les opérations sont décrites dans le [contrat OpenAPI](../api/openapi.json), tag `social`. Le module n'est pas ouvert sur Internet ; il est réservé aux étudiants attestés.

## Auteur et audience

L'auteur affiché est le véritable auteur. Le serveur conserve aussi, pour la traçabilité interne, la personne qui a publié (`posted_by`) : elle est visible de la modération, jamais des lecteurs. Le campus et la promotion d'origine sont déduits par le serveur, jamais du client.

| Auteur | Qui publie | Audiences possibles |
| --- | --- | --- |
| Étudiant (`self`) | tout étudiant attesté | son campus, ou sa promotion |
| Club ou BDE (`club`) | rôles disposant de `club.posts.publish` (président, responsable communication) | le campus du club, une liste explicite de campus (`campuses`), ou tous les campus (`all`) |
| Promotion (`promotion`) | délégué ou suppléant actif de la promotion | la promotion |

Un lecteur voit une publication si elle vise son campus, sa promotion, une liste de campus qui inclut le sien, ou tous les campus ; il voit toujours les siennes. La même règle s'applique au fil, aux liens directs, aux commentaires, aux réactions et aux signalements : une publication hors audience est **introuvable** (404). Les publications d'un club désactivé disparaissent.

## Interactions

- **Modifier ou supprimer** une publication : son auteur, ou pour un club ses publieurs actuels, ou pour une promotion ses délégués actuels. L'audience est immuable ; une suppression retire la publication du fil sans effacer sa trace interne.
- **Commentaires** : sur une publication accessible et non masquée ; chacun supprime les siens.
- **Réactions** : une par personne et par publication, dans une liste fermée (👍 ❤️ 🎉 😂 😮).
- **Texte seul** : aucun média ni lien enrichi dans ce pilote.

## Modération

- Tout lecteur peut **signaler** une publication ou un commentaire accessible, autre que le sien, avec un motif. Il ne peut avoir qu'un signalement ouvert par contenu.
- Les **modérateurs de campus** (`campus_moderator`) traitent les signalements des publications issues de leur campus ou qui le visent, y compris les publications intercampus. Les **modérateurs de promotion** (`class_moderator`) traitent celles de leur promotion.
- Un modérateur **classe** le signalement ou **masque** le contenu avec un motif. Le masquage clôt les autres signalements ouverts sur ce contenu. Le contenu masqué disparaît pour les lecteurs ; son auteur le voit encore, marqué `hidden`, et ne peut plus le modifier.
- Un modérateur ne décide jamais sur son propre contenu ni sur son propre signalement. Le signalant n'est pas identifié auprès de la modération.
- Toutes les décisions sont journalisées dans `social_events`.

## Rôles de campus et de promotion

L'administrateur global attribue `campus_moderator`, `class_moderator`, `class_delegate` et `class_deputy` (`POST /v1/admin/roles`), jamais à lui-même. Le titulaire doit être attesté sur ce campus ou dans cette promotion. Chaque rôle peut avoir une échéance (deux ans au plus) et reste révocable ; les attributions et révocations sont journalisées. `GET /v1/me/roles` les expose dans `scoped_roles`.

## Limites anti-abus

Par compte et par heure glissante : 20 publications, 60 commentaires, 20 signalements. Au-delà, l'API répond `429 rate_limited`. Le fil est paginé par curseur, 50 publications au plus par page.

## Hypothèses à valider

- Qui attribue les rôles de promotion : aujourd'hui l'administrateur global ; une désignation par l'établissement ou par élection reste possible.
- Qui peut publier en intercampus : aujourd'hui les clubs et le BDE seulement, pas les étudiants.
- Le masquage d'une publication intercampus par le modérateur d'un des campus visés s'applique à tous les campus.
- Il n'existe pas encore de recours contre une décision de modération, ni de levée du masquage.
- Les règles de modération et de visibilité intercampus restent à confirmer par APPEN et l'établissement.
