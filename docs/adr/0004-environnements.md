# 0004 — Environnements et disponibilité

Décision validée. Le processus exige `APP_ENV=dev` ou `production`. En dev seulement,
la configuration locale complète les variables injectées et le serveur écoute sur 127.0.0.1.
La présence d'un fichier ne choisit jamais un environnement. La production ignore les fichiers
locaux et la documentation y est inaccessible. Aucun mécanisme de démonstration dans le serveur
standard. Une démonstration avec identités fictives exigera une entrée de lancement isolée,
des données dédiées et des tests de refus intercampus.

Le contrôle initial du schéma et des droits dispose de cinq secondes. Une panne ultérieure
fait échouer `/health` sous deux secondes sans provoquer de boucle de redémarrage via `/live`.
Les journaux JSON UTC relient les requêtes à leur résultat. SIGINT et SIGTERM déclenchent
un arrêt HTTP borné avant la fermeture du pool. Tester panne, reprise et signaux sur instance
jetable. Une évolution vers un démarrage dégradé nécessiterait de réexaminer cette décision.
Pour un retour à l'ancien binaire, conserver APP_ENV explicite et ne jamais exposer le mode dev.
