# Module Missions et heures

Ce module couvre les étapes 4 à 8 du parcours associatif du MVP : attribution d'une mission, déclaration des heures, prévalidation par le club, approbation par l'administration scolaire, puis tableau de bord. Il est servi par les routes taguées `heures` du [contrat OpenAPI](../api/openapi.json). La décision est décrite dans l'[ADR 0008](adr/0008-heures.md).

## Modèle

- **Mission** (`missions`) : titre, description, volume de référence (1 à 6000 minutes), attributaire. Elle est attribuée par l'équipe officielle du club (président, vice-présidents, responsables) à un membre du club. Le volume de référence est indicatif et ne crédite rien.
- **Déclaration** (`hour_declarations`) : minutes réalisées (1 à 1440), commentaire, état. Elle est reliée à une mission, à un étudiant et à un club par une clé étrangère composée.
- **Registre** (`hour_ledger`) : en ajout seul. Il reçoit un crédit unique par déclaration approuvée, puis d'éventuels ajustements motivés. Le total acquis est la somme du registre.
- **Valideur délégué** (`hour_validators`) : un membre du club que le président a explicitement délégué, révocable.
- **Agent scolaire** (`school_agents`) : rôle métier distinct, limité à un campus. Il est provisionné par l'opérateur, jamais par l'API.
- **Journal** (`hour_events`) : en ajout seul. Il trace les attributions, transitions, ajustements et délégations, avec l'acteur et l'identifiant de requête. Il sert aussi d'historique au titulaire, sans l'identité de l'acteur.

## Cycle d'une déclaration

| Depuis | Action | Acteur | Vers |
| --- | --- | --- | --- |
| — | `POST /missions/{id}/declarations` | attributaire, membre du club | `submitted` |
| `submitted` | `prevalidate` | président ou délégué, autre que le déclarant | `prevalidated` |
| `submitted` | `return` / `refuse` (motif obligatoire) | président ou délégué | `returned` / `refused` |
| `returned` | `PATCH /me/hour-declarations/{id}` | titulaire | `submitted` (revues effacées de la ligne, conservées au journal) |
| `prevalidated` | `approve` | agent du campus du club, distinct du déclarant et du valideur du club | `approved` et crédit au registre |
| `prevalidated` | `return` / `refuse` (motif obligatoire) | agent du campus | `returned` / `refused` |
| `submitted`, `prevalidated`, `returned` | annulation | titulaire | `cancelled` |
| `approved` | ajustement motivé (`POST …/adjustments`) | agent du campus | `approved`, nouvelle écriture au registre |

Toute autre transition est refusée (`409 declaration_closed`). Une mission n'a qu'une déclaration vivante (`409 declaration_exists`) ; un refus ou une annulation la libère.

## Invariants garantis par la base

- Personne ne revoit sa propre déclaration, et la revue du club et celle de l'administration sont faites par deux personnes différentes (contraintes `CHECK`).
- Un seul crédit par déclaration (`ledger_one_credit`). Deux approbations simultanées : la seconde attend le verrou de la ligne, puis est refusée.
- Une déclaration approuvée ne peut plus être modifiée (déclencheur `freeze_approved`). Toute correction passe par le registre.
- Le registre refuse un ajustement sans crédit initial et un solde négatif par déclaration (déclencheur `ledger_balance`).
- Le rôle `studysen_api` n'a ni UPDATE ni DELETE sur le registre et le journal, ni écriture sur `school_agents`. Le contrôle de démarrage le vérifie.

## Hypothèses du pilote (à confirmer par le métier)

- Bornes : au plus 1440 minutes (24 h) par déclaration, au plus 6000 minutes de référence par mission, ajustement entre −1440 et +1440 minutes. Aucune règle d'arrondi : des minutes entières seulement.
- Les minutes approuvées sont les minutes déclarées. Une approbation partielle passe par un ajustement motivé.
- Pas d'état brouillon côté serveur : le brouillon reste sur le client et la création vaut soumission.
- La prévalidation revient au président et à ses délégués. Les vice-présidents et responsables n'en disposent pas implicitement.
- Si le président est lui-même déclarant, sa déclaration doit être prévalidée par un délégué. **Le circuit de remplacement d'un club sans délégué reste à décider.**
- Quotas par promotion, plafonds, cumul et transmission par lot ou par seuil : non implémentés.
- Le départ d'un membre n'efface ni ses missions ni ses crédits. Il empêche seulement toute nouvelle déclaration et met fin à sa délégation.
- Les files des valideurs et de l'administration sont bornées à 200 éléments, les plus anciens d'abord, et filtrables par `status`.

## Exploitation

Le provisionnement d'un agent scolaire se fait hors API, par le propriétaire du schéma. Cette action doit être tracée dans le registre des habilitations de l'établissement :

```sql
INSERT INTO studysen.school_agents (user_id, campus_id) VALUES ('<compte>', '<campus>');
UPDATE studysen.school_agents SET revoked_at = now() WHERE user_id = '<compte>' AND campus_id = '<campus>';
```

Pour réconcilier le total acquis d'un étudiant avec le registre :

```sql
SELECT user_id, sum(minutes) FROM studysen.hour_ledger GROUP BY user_id;
```
