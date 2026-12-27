# 0007 — Modules internes et frontières

**Statut : proposée, en attente de validation du mainteneur.**

## Contexte

L'[ADR 0001](0001-architecture.md) retient un monolithe modulaire avec un
point d'entrée `cmd/api` et un transport `net/http`. `AGENTS.md` donne une
arborescence indicative de domaines (`identity`, `clubs`, `memberships`,
`profiles`, `social`, `elections`, `missions`, `hours`, `audit`) sans imposer
leur création anticipée. Le dépôt ne contient aujourd'hui que `config`,
`database`, `httpapi`, `identity` et `profiles`.

## Options

- **Packages vides par domaine.** Reproduit l'arborescence cible mais livre du
  code mort et des frontières non éprouvées.
- **Un package fourre-tout.** Simple au départ, puis migrations coûteuses et
  règles d'autorisation dupliquées.
- **Modules créés à la demande, frontières documentées.** Retenu : chaque
  module naît avec sa première route et son test d'intégration, selon la
  règle de l'ADR 0001.

## Décision

### Nommage et périmètre

Les packages de domaine reprennent les noms d'`AGENTS.md` : `identity`,
`profiles`, puis `clubs`, `memberships`, `missions`, `hours`, `social`,
`elections` et `audit` lorsque leurs routes et tests l'exigeront. `elections`
reste isolé par campus et soumis à la validation métier avant tout usage.
Les packages d'infrastructure `config`, `database` et `httpapi` (transport)
coexistent avec les domaines ; ils ne contiennent aucune règle métier.

### Règles de dépendances

- Le transport (`httpapi`) appelle les modules métier ; les modules métier
  reçoivent la transaction `pgx.Tx` de l'appelant et n'ouvrent pas de
  transaction propre.
- Un module ne dépend d'un autre que par ses fonctions exportées, pour une
  relation explicitement justifiée. `profiles` dépend d'`identity` pour le
  type `Session` et la fermeture de compte ; aucune autre dépendance
  inter-domaines n'est admise sans ADR ou note dans le code.
- Aucun cycle d'imports. Les invariants multi-modules (par exemple une
  adhésion qui conditionne une mission) sont portés par le module
  propriétaire de l'écriture, dans une transaction unique.
- Les erreurs métier sont des valeurs sentinelles exportées par le module
  producteur ; le transport les traduit en réponses HTTP sans en divulguer
  la cause interne.

### Audit

Les événements sensibles sont écrits dans `studysen.security_audit_events`
par le module propriétaire de l'action. `internal/audit` ne sera créé que
lorsqu'une préoccupation transverse (rétention, lecture restreinte,
export) dépassera les écritures locales.

### Extraction vers un service

Un module ne devient un service indépendant que sur besoin démontré :
cycle de déploiement propre, charge ou isolation institutionnelle mesurée.
Sa surface exportée doit alors être traitée comme un contrat versionné,
avec tests de contrat, avant toute extraction. L'extraction ne modifie ni
le schéma ni les invariants transactionnels.

## Conséquences

- Pas de package vide ni d'abstraction anticipée ; la structure effective
  reste lisible dans `internal/`.
- Les frontières sont vérifiables par inspection des imports et par les
  tests d'intégration sous `tests/`.
- Le couplage `profiles` → `identity` est assumé et documenté ; un second
  couplage de ce type devra être justifié de la même façon.
- `memberships`, `missions` et `hours` dépendent de `clubs` pour le rôle et
  l'équipe officielle ; `memberships` dépend aussi de `profiles` pour
  l'onboarding. Voir l'[ADR 0008](0008-heures.md).

## Réévaluation

Réexaminer ce découpage si un domaine exige un déploiement ou un scaling
indépendant, si les transactions inter-modules deviennent un goulot, ou si
une équipe distincte prend la propriété d'un module. Le retour à un autre
découpage interne ne requiert aucune migration de données.
