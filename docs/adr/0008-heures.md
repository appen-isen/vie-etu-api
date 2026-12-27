# 0008 — Missions, validation des heures et registre

**Statut : proposée, en attente de validation du mainteneur et du métier.**

## Contexte

Le MVP doit relier une mission, une déclaration d'heures, une prévalidation par le club et une approbation administrative. Le tableau de bord doit afficher les heures acquises, celles en attente et l'historique. Les règles du projet imposent : aucun auto-contrôle, un crédit unique, des corrections traçables, des minutes entières et des transitions explicites.

## Options

- **Un compteur d'heures sur l'étudiant.** Simple, mais il est impossible de réconcilier, de corriger ou de prouver l'unicité d'un crédit.
- **Une seule table de déclarations portant les minutes approuvées.** Les corrections écrasent l'historique.
- **Des déclarations à états et un registre en ajout seul.** Retenu : l'état décrit le circuit de revue et le registre porte la valeur créditée. Le total se recalcule à tout moment.

## Décision

- `internal/missions` et `internal/hours` naissent avec leurs routes. `hours` porte les déclarations, les délégations et le registre. Les deux modules dépendent de `clubs` (rôle et équipe officielle) : ce couplage est justifié au sens de l'ADR 0007. Aucun cycle n'est introduit.
- Chaque transition verrouille la ligne de la déclaration (`FOR UPDATE`) puis vérifie l'acteur, la séparation des revues et l'état courant. L'approbation écrit l'état et le crédit dans la même transaction.
- Les invariants critiques sont doublés en base : contraintes d'auto-contrôle et de séparation, index unique du crédit, déclarations approuvées figées, solde non négatif par déclaration.
- Les agents scolaires sont un rôle distinct par campus, provisionné hors API. Le président APPEN et le BDE n'ont aucun droit implicite de validation.
- Les délégations de prévalidation sont accordées et révoquées par le président du club. Elles sont journalisées dans `hour_events`.
- Les identifiants d'acteurs sont des références opaques sans clé étrangère, afin que la suppression d'un compte ne bloque pas les écritures d'autrui.

## Conséquences

- Le total acquis est toujours égal à la somme du registre. Un ajustement négatif ne peut pas rendre le solde d'une déclaration négatif.
- Effacer le compte d'un étudiant efface ses déclarations et ses crédits par cascade. Le journal conserve des références opaques.
- Les règles officielles (quotas, plafonds, arrondis, circuit de remplacement) restent des hypothèses, documentées dans [heures.md](../heures.md).

## Retour arrière

La migration 00005 est additive. Son retour arrière refuse toute suppression dès qu'une ligne existe. Pour désactiver le module sans perte, il faut revenir au binaire précédent : les tables restent en place, sans être lues.
