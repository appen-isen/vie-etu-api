# Contribuer à Studysen API

Ce guide résume les règles du projet : métier, sécurité, qualité et tests.

## Avant de coder

- Partir d'une issue décrivant le besoin et les critères d'acceptation. Faire valider tout changement structurant par le mainteneur avant de l'implémenter.
- Lire les packages voisins, les tests existants et les [ADR](docs/adr/), puis reprendre leurs conventions.
- Utiliser uniquement des données fictives. Ne jamais importer de données étudiantes réelles ni d'identifiants ISEN/WebAurion.

## Branches et commits

- Créer une branche `feat/<issue>-<description>` ou `fix/<issue>-<description>`. Aucun push direct sur `master`.
- Écrire les messages en [Conventional Commits](https://www.conventionalcommits.org/fr/) (`feat:`, `fix:`, `docs:`…).
- Une PR par objectif cohérent, revue par une personne indépendante avant la fusion.

## Qualité exigée

- Documenter le contrat dans [`api/openapi.json`](api/openapi.json) avant de modifier une route.
- Écrire les tests dans la même PR que le code : cas nominal, refus d'autorisation, entrées invalides et concurrence lorsque c'est pertinent. Les règles SQL se testent sur PostgreSQL.
- Ne laisser aucun code mort, aucune dépendance inutile, aucun lint désactivé.
- Ajouter une nouvelle migration plutôt que modifier une migration déjà appliquée.

Avant d'ouvrir la PR :

```bash
make check
make test-integration
```

## Sécurité

Ne jamais committer de secret, de `.env` ou de sauvegarde. `make check` lance Gitleaks sur l'historique et les fichiers non suivis. Signaler une vulnérabilité en privé au mainteneur plutôt que dans une issue publique.
