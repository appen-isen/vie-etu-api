# Brancher l'application mobile

Ce guide s'adresse aux développeurs de l'application [studysen](https://github.com/appen-isen/studysen) (TypeScript). Le client de l'API n'est pas écrit à la main : il est **généré depuis le contrat OpenAPI**, avec les types, les règles de validation et les hooks de requête.

## L'essentiel

| | |
| --- | --- |
| URL de production | `https://api.studysen.fr` |
| Contrat | [`api/openapi.json`](../api/openapi.json) (OpenAPI 3.1), 72 opérations, chacune avec un `operationId` |
| Documentation interactive | Swagger UI en local : `make run` puis <http://127.0.0.1:8080/swagger/index.html> (absente en production) |
| Connexion | Code ou lien par courriel, puis session renouvelable : voir [sessions.md](sessions.md) |
| Erreurs | Corps JSON `{"code": "…", "request_id": "…"}`. Se fier à `code`, stable, et afficher `request_id` dans les rapports de bug |

Pendant le pilote, l'API est réservée aux testeurs : le téléphone doit avoir l'application Cloudflare One (WARP) connectée à l'organisation, sinon Cloudflare refuse la requête avant l'API ([détails](deploiement.md#réserver-lapi-aux-testeurs-du-pilote)).

Toutes les routes métier exigent une session. Sans jeton, l'API répond `401 {"code":"invalid_proof"}`, même pour lister les clubs.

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

`openapi-ts.config.ts` : épingler le contrat sur une **version publiée** (tag), pour que la génération soit reproductible.

```ts
import { defineConfig } from '@hey-api/openapi-ts';

export default defineConfig({
  input: 'https://raw.githubusercontent.com/appen-isen/vie-etu-api/v0.2.4/api/openapi.json',
  output: 'src/api',
  plugins: ['@hey-api/client-fetch', 'zod', '@tanstack/react-query'],
});
```

```bash
npx openapi-ts        # régénère src/api ; ne jamais modifier ces fichiers à la main
```

Pour suivre une nouvelle version de l'API : changer le tag, régénérer, puis laisser TypeScript signaler ce qui a changé.

## Utiliser le client

```ts
import { createClient } from './api/client';
import { getMyProfile } from './api/sdk.gen';
import { zUpdateMyProfileBody } from './api/zod.gen';

export const api = createClient({
  baseUrl: 'https://api.studysen.fr',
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

Le client généré depuis le contrat actuel compile en TypeScript strict et répond correctement depuis Node contre `https://api.studysen.fr` : `401 invalid_proof` sans session, et règles zod appliquées (`" ana"`, un pseudonyme de 65 caractères et `"é"` refusés). Un test du contrat (`make docs`) empêche les motifs qui casseraient le code généré.
