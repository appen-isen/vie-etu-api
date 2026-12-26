# vie-etu-api
New api for vie-etu

## Demarrage

```bash
cp .env.example .env.dev          # une fois, puis adapter les valeurs
make db-up                        # postgres + adminer (podman)
make run                          # api sur :8080
curl localhost:8080/health        # {"status":"ok","environnement":"developpement"}
```

Doc API (dev uniquement) : http://localhost:8080/swagger/index.html

En prod : exporter `APP_ENV=production` et `DATABASE_URL` via la
plateforme — aucun fichier .env n'est lu, la doc n'est pas exposee.

## Commandes

| Cible | Effet |
|---|---|
| `make run` | lance l'api |
| `make test` | tests (aucune base requise) |
| `make lint` / `fmt` / `vet` | golangci-lint / gofmt / go vet |
| `make docs` | regenere la spec OpenAPI dans `docs/` |
| `make db-up` / `db-down` / `db-reset` | base locale (reset = volume vide) |

Outils requis dans `$(go env GOPATH)/bin` :

```bash
go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest
go install github.com/swaggo/swag/cmd/swag@latest
```

## Structure

```text
cmd/api/       point d'entree
internal/      config · database · httpapi · domain (metier)
tests/         tests black-box, miroir de internal/
docs/          spec OpenAPI generee par swag
```
