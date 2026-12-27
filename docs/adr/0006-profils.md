# 0006 — Profils et affiliation du pilote

**Décision validée par le mainteneur pour le pilote fictif.** Les choix de visibilité et de vérification
restent à confirmer avant tout usage réel. Voir les [critères de recette](../profils.md).

L’[ADR IAM](0005-iam-sans-mot-de-passe.md) réserve la création des tables à
leur premier usage. Le module Profils a besoin d’un titulaire authentifié,
de son état et d’une affiliation vérifiable. Réutiliser les identités et
sessions du modèle IAM, avec un seul UUID et un seul pseudonyme par compte.
Le premier périmètre est la validation d’un accès opaque en base. Les fixtures
créent les comptes et les sessions dans le projet de test isolé. Aucun jeton
de développement, identifiant fourni par le client ou rôle implicite dans le
serveur. Le futur émetteur devra limiter l’accès initial à l’onboarding.

Une consultation de profil, y compris au sein d’une liste, exige deux comptes
actifs et deux attestations valides du même campus. Les noms et la promotion
sont privés par défaut. Un étudiant peut masquer sa fiche entière. Le pseudo
sert à la recherche. Un index unique sur sa forme ASCII en minuscules décide
les collisions. L’avatar est choisi dans une collection de symboles locaux,
sans stockage de médias ni requête vers un serveur tiers.

L’API peut proposer un couple campus et promotion dans une demande. La décision
appartient à un opérateur de recette distinct, hors API publique. L’affiliation
vérifiée reste applicable jusqu’à remplacement, expiration ou retrait. Renvoyer
404 pour une fiche inaccessible, même si son identifiant est connu.

La désactivation réserve les données et le pseudo. La suppression efface le
compte et ses données dépendantes, après confirmation et preuve récente.
Seul le journal restreint conserve une référence opaque pour la traçabilité.
La conservation des sauvegardes et du journal reste à valider avant usage réel.

Limiter les recherches, détails et éditions à 60 opérations par compte et
par fenêtre d’une minute dans PostgreSQL. Un point de sauvegarde sépare la
réservation de quota de l’écriture de profil. Un refus métier compte sans
persister de modification partielle. Ce seuil est une hypothèse du pilote.

Utiliser une migration additive et un binaire compatible pour le retour arrière.
Ne jamais annuler automatiquement une suppression de compte par restauration.
Les écrans, l’envoi de courriels, les clubs et le réseau social restent hors lot.
