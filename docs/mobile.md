# Brancher l'application mobile

Ce guide s'adresse aux développeurs de l'application [studysen](https://github.com/appen-isen/studysen) (TypeScript). Le client de l'API n'est pas écrit à la main : il est **généré depuis le contrat OpenAPI**, avec les types, les règles de validation et les hooks de requête.

## L'essentiel

| | |
| --- | --- |
| Pendant le développement | **API de développement partagée** : `https://api-dev.studysen.fr`, données fictives, déployée à chaque fusion sur `develop` ([voir plus bas](#développer-avec-lapi-partagée)) |
| Builds publiés dans les stores | `https://api.studysen.fr` (production), uniquement |
| Contrat | [`api/openapi.json`](../api/openapi.json) (OpenAPI 3.1), 72 opérations, chacune avec un `operationId` |
| Documentation interactive | Swagger UI en local seulement : `make run` puis <http://127.0.0.1:8080/swagger/index.html> |
| Connexion | Code ou lien par courriel, puis session renouvelable : voir [sessions.md](sessions.md) |
| Erreurs | Corps JSON `{"code": "…", "request_id": "…"}`. Se fier à `code`, stable, et afficher `request_id` dans les rapports de bug |

Toutes les routes métier exigent une session. Sans jeton, l'API répond `401 {"code":"invalid_proof"}`, même pour lister les clubs.

## Développer avec l'API partagée

L'API de production sert uniquement l'application publiée dans les stores. Pour développer, l'équipe mobile utilise une **API de développement partagée**, sur le même serveur mais entièrement séparée de la production : base, comptes, tunnel et secrets distincts. Rien ne nécessite de cloner ni de lancer ce dépôt.

| | |
| --- | --- |
| URL | `https://api-dev.studysen.fr`, joignable depuis n'importe quel téléphone ou émulateur, en HTTPS |
| Version | Le dernier commit de `develop` : une route fusionnée sur `develop` y est disponible quelques minutes plus tard |
| Comptes | Adresses **fictives** en `<nom>@etu.dev.studysen.fr`. Chaque nouvelle adresse crée un compte. Ne jamais utiliser une vraie adresse |
| Codes de connexion | Aucun courriel ne part. Ils arrivent dans Mailpit : <https://mail-dev.studysen.fr>, identifiant `equipe`, mot de passe donné par le mainteneur |
| Données | Un campus, une promotion et trois clubs fictifs. Tout peut être effacé lors d'une remise à zéro |

L'API partagée tourne en mode production : pas de Swagger ni de `/dev/context`, comme l'impose l'[ADR 0004](adr/0004-environnements.md).

**Séparer les environnements dans l'application**, par une variable Expo :

```ts
// src/config.ts
export const API_URL = process.env.EXPO_PUBLIC_API_URL ?? 'https://api-dev.studysen.fr';
```

```json
// eas.json : seuls les builds « production » visent l'API de production
{
  "build": {
    "development": { "developmentClient": true, "env": { "EXPO_PUBLIC_API_URL": "https://api-dev.studysen.fr" } },
    "preview":     { "env": { "EXPO_PUBLIC_API_URL": "https://api-dev.studysen.fr" } },
    "production":  { "env": { "EXPO_PUBLIC_API_URL": "https://api.studysen.fr" } }
  }
}
```

Puis `createClient({ baseUrl: API_URL, … })`.

### Pour modifier l'API elle-même : l'API locale

Qui travaille sur une route pas encore fusionnée peut lancer l'API sur son poste, depuis ce dépôt (Go 1.27 et Podman requis) : `make run`, puis `make seed`. Elle écoute volontairement sur `127.0.0.1:8080` : depuis l'émulateur Android, `http://10.0.2.2:8080` ; depuis un téléphone Android en USB, `adb reverse tcp:8080 tcp:8080`. Adresses `<nom>@campus.example.test`, codes dans Mailpit sur <http://127.0.0.1:18025>. Android n'accepte ce HTTP non chiffré qu'en build de développement (`expo-build-properties`, `android.usesCleartextTraffic`).

## Générer le client

Outil : [`@hey-api/openapi-ts`](https://heyapi.dev). En une commande, il produit à partir du contrat :

- `types.gen.ts` : les types de chaque requête et réponse ;
- `sdk.gen.ts` : une fonction par opération (`getMyProfile`, `listClubs`…) ;
- `zod.gen.ts` : les **règles de validation** du contrat (longueurs, motifs, formats) en schémas [zod](https://zod.dev), à réutiliser dans les formulaires ;
- `@tanstack/react-query.gen.ts` : les options de requête pour [TanStack Query](https://tanstack.com/query) (cache, rechargement).

Dans le dépôt mobile :

```bash
npm i -D @hey-api/openapi-ts@0.99.0
npm i zod@4.6.7 @tanstack/react-query@5.109.0
```

`openapi-ts.config.ts` lit le contrat directement sur GitHub : en développement, celui de `develop`, qui correspond à l'API partagée ; pour un build publié, celui de la **version publiée** (tag) que vise ce build.

```ts
import { defineConfig } from '@hey-api/openapi-ts';

const ref = process.env.OPENAPI_REF ?? 'develop';   // build publié : OPENAPI_REF=v0.2.4

export default defineConfig({
  input: `https://raw.githubusercontent.com/appen-isen/vie-etu-api/${ref}/api/openapi.json`,
  output: 'src/api',
  plugins: ['@hey-api/client-fetch', 'zod', '@tanstack/react-query'],
});
```

```bash
npx openapi-ts        # régénère src/api ; ne jamais modifier ces fichiers à la main
```

Après une fusion sur `develop`, ou avant un build publié : régénérer, puis laisser TypeScript signaler ce qui a changé.

## Utiliser le client

```ts
import { createClient } from './api/client';
import { getMyProfile } from './api/sdk.gen';
import { zUpdateMyProfileBody } from './api/zod.gen';
import { API_URL } from './config';

export const api = createClient({
  baseUrl: API_URL,
  // Appelé pour chaque opération protégée. Pendant la connexion : continuation
  // et secret de contexte ; ensuite : jeton d'accès, et contextSecret() rend
  // undefined (l'en-tête n'est alors pas envoyé).
  auth: (scheme) => (scheme.name === 'X-Studysen-Context' ? contextSecret() : bearerToken()),
});

const { data, error } = await getMyProfile({ client: api });
// data : profil typé ; error : {code, request_id} typé

// Mêmes règles que le serveur, avant l'envoi :
const ok = zUpdateMyProfileBody.safeParse({ pseudonym: saisie }).success;
```

Les règles zod reprennent le contrat, mais le serveur reste seul juge : il vérifie aussi les droits et l'état des données. Une réponse `400` ou `409` doit toujours être affichée proprement.

## Sessions

Le parcours complet est décrit dans [sessions.md](sessions.md). Côté client, trois points comptent :

1. **Stockage** : jeton de renouvellement dans le stockage sécurisé du téléphone (`expo-secure-store` : Keychain, Keystore). Jamais dans `AsyncStorage`.
2. **Renouvellement unique** : un seul `refreshSession` à la fois. Présenter deux fois le même jeton de renouvellement révoque toute la session.
   ```ts
   let refreshing: Promise<void> | null = null;
   export function refreshOnce() {
     refreshing ??= renewTokens().finally(() => { refreshing = null; });
     return refreshing;
   }
   ```
   `renewTokens` appelle `refreshSession`, puis remplace **ensemble** les deux jetons reçus.
3. **Après un `401`** sur un appel métier : `await refreshOnce()`, puis rejouer l'appel **une seule fois**. Si le renouvellement échoue, retourner à l'écran de connexion.

## Vérifié

- Le client généré depuis le contrat compile en TypeScript strict. Contre l'API, il reçoit `401 invalid_proof` sans session, et les règles zod refusent `" ana"`, un pseudonyme de 65 caractères et `"é"`.
- Sur l'API locale comme sur une reproduction de l'API partagée (mode production, configuration de `deploy/dev/install.sh`, vrais conteneurs), le parcours complet fonctionne : défi par courriel, code lu dans Mailpit, vérification, profil, session, puis `GET /v1/clubs`.
- Non testés ici : l'émulateur et `adb reverse`.
- Un test du contrat (`make docs`) empêche les motifs qui casseraient le code généré.
