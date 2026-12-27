# 0001 — Monolithe modulaire

Décision validée pour les fondations.

Le module Go existant garde son chemin et son point d'entrée `cmd/api`. Le serveur standard
`net/http` couvre les routes et délais nécessaires. Ajouter un routeur externe ou plusieurs
services augmenterait les dépendances sans répondre à un besoin du parcours.

Le point d'entrée assemble configuration, pool et transport. Les futures règles métier resteront
indépendantes du transport et du SQL dans le module qui les porte. Le package `domain`, limité à
un commentaire sans consommateur, disparaît. On ajoutera un module quand une route et un test
d'intégration l'exigeront. Les tests externes sous `tests/` vérifient les comportements.
Réexaminer ce choix si un domaine exige un cycle de déploiement indépendant. Un retour à la
version précédente ne requiert aucune modification de données pour ce découpage.
