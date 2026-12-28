# Profils étudiants, campus et promotions

## État de départ et périmètre

Le serveur de départ expose `/live` et `/health`. La PR 1 IAM a décrit
`/v1/me`, les sessions et les affiliations sans publier les opérations.
La migration 00001 fournit seulement le schéma et ses permissions. Ce lot
réutilise le pool pgx, les comptes PostgreSQL séparés, Goose, le routeur,
OpenAPI 3.1.1, le journal HTTP et la base isolée des tests.

Le pilote utilise uniquement des données fictives. Aucun accès à WebAurion,
au dépôt mobile ou à une source scolaire réelle. Les adhésions seront
exposées après intégration du domaine Clubs et de ses règles de visibilité.
Le contrat actuel ne renvoie aucune adhésion inventée.

## Critères d’acceptation

| Scénario | Résultat observable |
| --- | --- |
| Premier accès authentifié | Le titulaire peut consulter son état et les référentiels. L’annuaire reste fermé tant que le profil obligatoire et l’attestation ne sont pas complets. |
| Création et édition | Pseudo, nom, prénom et couple campus/promotion sont requis à la création. Une édition partielle conserve les autres valeurs. Un champ inconnu, une valeur invalide ou un privilège demandé annule toute la mutation. |
| Collision de pseudo | Deux créations simultanées pour le même pseudo, casse comprise dans la normalisation, donnent un succès et un conflit 409. Le compte perdant peut réessayer avec un autre pseudo. |
| Affiliation | Un couple inexistant ou incohérent échoue. La demande appartient uniquement à son auteur. Seule une décision indépendante peut modifier l’affiliation vérifiée. Le refus et le rejeu sont testés. |
| Confidentialité | Aucun e-mail, preuve, session ou demande en attente sur un profil public. Les mêmes droits et réglages s’appliquent en accès direct, en recherche et entre pages. Un profil inaccessible est indiscernable d’un profil absent. |
| Recherche | Taille bornée, ordre stable, aucun doublon entre deux pages à données constantes. Les résultats vides constituent un succès. |
| Cycle de vie | Aucun changement d’identifiant. Une authentification récente et une confirmation explicite sont exigées pour la désactivation ou la suppression. Toutes les sessions deviennent inutilisables et le profil disparaît de l’annuaire. |
| Régression | Les sondes, l’isolation des secrets, les contrats IAM différés, les migrations et la restauration restent vérifiés. Les jetons manquants, altérés, expirés et révoqués sont refusés. |

## Incréments de recette

| Lot | Périmètre et vérification | Risque et retour arrière |
| --- | --- | --- |
| 1. Contrat et stockage | `api/`, `migrations/00002_profiles.sql`, `internal/database/`. Tester montée, refus sur schéma ancien, privilèges et restauration. | Perte de données. Le retour SQL refuse une base peuplée. |
| 2. Titulaire | `internal/identity/`, `internal/profiles/` et `internal/httpapi/`. Vérifier preuve, profil initial, collision et révocation. | Écriture partielle ou session périmée. Retirer les routes avec le binaire précédent et conserver la base. |
| 3. Affiliation et annuaire | Même domaine, tests HTTP et PostgreSQL dans `tests/`. Vérifier les décisions et les deux projections avant et après transfert. | Fuite intercampus. Couper la consultation, retirer les attestations en cause et examiner l’audit. |

La livraison de chaque lot suppose les contrôles du dépôt et une revue de
ses permissions. Les décisions du pilote sont consignées dans
[l’ADR 0006](adr/0006-profils.md).

## Parcours et intégration

Le [contrat en service](../api/openapi.json) accepte un jeton d’accès opaque
dans `Authorization: Bearer`. L’API vérifie l’empreinte SHA-256 des 32 octets
décodés depuis le format base64url sans remplissage. Aucun accès par un
identifiant transmis par le client. Le [pilote IAM](iam-email.md) autorise aussi une continuation liée au contexte
pour lire les campus et son profil, puis effectuer l’inscription initiale.
Après celle-ci, la continuation ne permet de changer que le pseudo.

1. Lire `GET /v1/me`. Si `onboarding_required` est vrai, présenter le formulaire
   obligatoire. Lire `GET /v1/campuses` pour proposer les promotions du campus.
   Changer de campus dans le formulaire efface la sélection de promotion.
2. Envoyer un objet JSON à `PATCH /v1/me`. Par exemple, avec deux identifiants
   fictifs à remplacer par ceux du référentiel de recette.

   ```json
   {
     "pseudonym": "lune_42",
     "first_name": "Ari",
     "last_name": "Exemple",
     "avatar": "🌙",
     "bio": "Atelier de théâtre",
     "campus_id": "d0d70190-675e-4587-8ba3-ac59543ba4fd",
     "promotion_id": "8bc7e256-82ea-4a57-914c-77ee3327aba5"
   }
   ```

3. L’inscription du profil se termine avec la première écriture complète.
   La déclaration reste `pending`. Une nouvelle déclaration remplace la
   précédente, y compris si les valeurs sont identiques. Envoyer uniquement
   les champs modifiés lors d’une édition. Effacer l’avatar ou la biographie
   avec la chaîne vide. Corps JSON limité à 8 Kio. Les noms comportent de 1 à
   80 caractères, sans espaces périphériques ni caractères de contrôle.
4. Seule `affiliation` fait foi. Une décision `approved` passée peut coexister
   avec une affiliation nulle après expiration ou retrait. Une demande rejetée
   peut être corrigée. Le profil personnel reste accessible dans tous ces cas.
5. Lire `GET /v1/students?q=lune&limit=20`. Le préfixe du pseudo est littéral,
   insensible à la casse ASCII. Reprendre avec `cursor` égal à `next_cursor`
   et les mêmes critères. Son absence marque la fin. L’ordre par UUID ne
   dépend pas du pseudo. Le titulaire apparaît s’il est visible. Un profil
   masqué peut toujours consulter les autres. Le détail `GET /v1/students/{id}`
   applique la même visibilité. Le nom, le prénom et la promotion sont omis
   par défaut. Le campus vérifié, le pseudo, l’avatar et la biographie sont
   visibles sur les fiches publiées. Aucune adresse de compte n’est copiée.
6. `POST /v1/me/deactivation` conserve le compte suspendu et réserve le pseudo.
   `DELETE /v1/me` supprime le compte, le profil, les sessions, l’attestation
   et la demande, et libère le pseudo. Ces deux choix sont distincts et
   exigent `{"confirm":true}` et une authentification de moins de cinq minutes.
   Après désactivation, aucune réactivation en libre-service dans le pilote.

Le pilote limite à 60 opérations par fenêtre d’une minute la recherche,
les accès directs et les éditions du profil réunis, tous appareils d’un compte
confondus. Les collisions, les refus métier et les fiches absentes comptent.
Une indisponibilité SQL annule la transaction. La consultation du profil
personnel et la fermeture du compte restent accessibles hors quota.

### États à raccorder au design system mobile

Aucun écran dans ce dépôt. À l’intégration mobile, vérifier les primitives
existantes dans `components/ui/`, les thèmes et le focus du lecteur d’écran.

| Réponse ou état | Comportement attendu du client |
| --- | --- |
| Chargement ou envoi | Indiquer la progression, conserver le brouillon et empêcher la double soumission avec le bouton existant. |
| 200 ou 204 | Utiliser la réponse enregistrée comme état de référence. Montrer la décision avec un libellé explicite. Après fermeture, purger secrets et caches. |
| 200 avec liste vide | Annoncer « Aucun profil trouvé ». Pour un campus sans promotion, bloquer la soumission et indiquer que le référentiel doit être complété. |
| 400 ou 409 | Rattacher le message au champ concerné. Sur `pseudonym_taken`, conserver les autres valeurs et proposer de modifier le pseudo. |
| 401 ou 403 | Fermer les données privées si la session a expiré. Selon le code, reprendre l’inscription, afficher la demande ou exiger une nouvelle preuve. |
| 404 | Afficher « Profil indisponible » et retirer la fiche du cache. |
| 429 | Attendre le délai `Retry-After` avant un nouvel essai. |
| 503 ou hors connexion | Signaler l’échec, relire l’état avant un nouvel envoi. Aucun rejeu automatique d’une clôture ou d’une déclaration. |

### Vérification et exploitation

Exécuter `make test-integration` depuis la racine. Le script crée un projet
Compose distinct et démarre le binaire instrumenté. Les fixtures Go refusent
une base sans marqueur de recette. Elles provisionnent comptes, sessions,
campus et promotions via le rôle de migration. La suite compare les échanges
HTTP réels à OpenAPI, inspecte la base puis détruit le projet temporaire.

L’opérateur de recette contrôle indépendamment le titulaire, la référence
stable et le couple campus/promotion. Il appelle sous son accès SQL isolé
`studysen.review_affiliation(reviewer, target, request, subject, campus, promotion, expires, approve)`.
Les six premiers paramètres sont des UUID. La référence de personne provient
de la source fictive, jamais du profil. La décision et l’audit partagent
la transaction. La précédente attestation est remplacée à l’acceptation.
Un retrait positionne `revoked_at` et ferme l’accès dès la prochaine requête.
Les droits SQL, l’expiration et les décisions sont testés par le
[scénario de recette](../tests/integration/profiles_test.go).

La [migration](../migrations/00002_profiles.sql) ne précharge aucun compte.
Le retour arrière privilégie le binaire précédent avec schéma conservé.
Révoquer les sessions avant toute remise en service d’une sauvegarde.
L’audit restreint conserve les références opaques, l’opération, l’instant et
la corrélation après effacement du compte. Les durées, la procédure de
réactivation et l’autorité réelle de vérification restent à valider.
