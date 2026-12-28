# Brancher l'application mobile

Ce guide s'adresse aux développeurs de l'application [studysen](https://github.com/appen-isen/studysen) (TypeScript). Le client de l'API n'est pas écrit à la main : il est **généré depuis le contrat OpenAPI**, avec les types, les règles de validation et les hooks de requête.

## L'essentiel

| | |
| --- | --- |
| Pendant le développement | **API locale**, lancée sur ton poste : `http://127.0.0.1:8080`, données fictives ([voir plus bas](#développer-contre-lapi-locale)) |
| Builds publiés dans les stores | `https://api.studysen.fr` (production), uniquement |
| Contrat | [`api/openapi.json`](../api/openapi.json) (OpenAPI 3.1), 72 opérations, chacune avec un `operationId` |
| Documentation interactive | Swagger UI en local : `make run` puis <http://127.0.0.1:8080/swagger/index.html> (absente en production) |
| Connexion | Code ou lien par courriel, puis session renouvelable : voir [sessions.md](sessions.md) |
| Erreurs | Corps JSON `{"code": "…", "request_id": "…"}`. Se fier à `code`, stable, et afficher `request_id` dans les rapports de bug |

Toutes les routes métier exigent une session. Sans jeton, l'API répond `401 {"code":"invalid_proof"}`, même pour lister les clubs.

## Développer contre l'API locale

L'API de production sert uniquement l'application publiée dans les stores. Pendant le développement, l'application parle à une API lancée sur ton poste, avec sa propre base, des données fictives et une fausse boîte mail. Rien de ce que tu fais en développement n'atteint la production.

**1. Lancer l'API**, depuis ce dépôt :

```bash
make run      # PostgreSQL, migrations, Mailpit et API sur http://127.0.0.1:8080
make seed     # une fois : campus, promotion et trois clubs fictifs
```

**2. Choisir l'URL selon l'appareil.** L'API de développement n'écoute que sur `127.0.0.1`, volontairement :

| Appareil | URL de l'API | Remarque |
| --- | --- | --- |
| Émulateur Android | `http://10.0.2.2:8080` | `10.0.2.2` désigne le poste depuis l'émulateur |
| Téléphone Android en USB | `http://127.0.0.1:8080` | après `adb reverse tcp:8080 tcp:8080` |
| iPhone, ou téléphone sans câble | URL HTTPS d'un tunnel temporaire | par exemple `cloudflared tunnel --url http://127.0.0.1:8080`, qui affiche une adresse `https://….trycloudflare.com`. Le couper après usage : il rend l'API locale joignable par toute personne qui connaît cette adresse |

Android refuse par défaut le HTTP non chiffré hors build de développement. Si une requête `http://` échoue, l'autoriser **seulement pour le profil de développement**, avec le plugin `expo-build-properties` (`android.usesCleartextTraffic`).

**3. Se connecter.** Les adresses acceptées en développement sont fictives : `<nom>@campus.example.test` ou `<nom>@info.example.test`. Le code à six chiffres n'est pas envoyé : il arrive dans Mailpit, <http://127.0.0.1:18025>, sur ton poste. Chaque nouvelle adresse crée un nouveau compte.

**4. Séparer les environnements dans l'application**, par une variable Expo :

```ts
// src/config.ts
export const API_URL = process.env.EXPO_PUBLIC_API_URL ?? 'http://10.0.2.2:8080';
```

```json
// eas.json : seuls les builds « production » visent l'API de production
{
  "build": {
    "development": { "developmentClient": true, "env": { "EXPO_PUBLIC_API_URL": "http://10.0.2.2:8080" } },
    "preview":     { "env": { "EXPO_PUBLIC_API_URL": "http://10.0.2.2:8080" } },
    "production":  { "env": { "EXPO_PUBLIC_API_URL": "https://api.studysen.fr" } }
  }
}
```

Puis `createClient({ baseUrl: API_URL, … })`. Les routes en cours de développement dans l'API sont disponibles en local dès qu'elles sont dans le code : il n'est pas nécessaire d'attendre une version publiée.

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

`openapi-ts.config.ts` : en développement, générer depuis l'API locale, pour avoir les routes en cours. Pour un build publié, épingler le contrat sur la **version publiée** (tag) que vise ce build.

```ts
import { defineConfig } from '@hey-api/openapi-ts';

export default defineConfig({
  // Développement : contrat servi par l'API locale (make run).
  // Build publié : 'https://raw.githubusercontent.com/appen-isen/vie-etu-api/v0.2.4/api/openapi.json'
  input: process.env.OPENAPI_INPUT ?? 'http://127.0.0.1:8080/swagger/doc.json',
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
- Sur l'API locale (`make run`, `make seed`), le parcours complet fonctionne : défi par courriel, code lu dans Mailpit, vérification, profil, session, puis `GET /v1/me` et `GET /v1/clubs`.
- Non testés ici : l'émulateur, `adb reverse` et le tunnel temporaire.
- Un test du contrat (`make docs`) empêche les motifs qui casseraient le code généré.
