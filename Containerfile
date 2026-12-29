# Image de production de l'API Studysen et migrateur ponctuel.
#   podman build --target api -t localhost/studysen-api:<version> .
#   podman build --target migrate -t localhost/studysen-migrate:<version> .
# Les images de base sont épinglées par empreinte ; les mettre à jour ensemble.
FROM docker.io/library/golang:1.27.5-bookworm@sha256:d545147393d9f53226bb60624f0f53a6173493c9d3eb456ec800e15b9152036e AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOFLAGS=-trimpath GOTOOLCHAIN=local
COPY go.mod go.sum ./
RUN go mod download && go mod verify
COPY api ./api
COPY cmd ./cmd
COPY internal ./internal
RUN go build -buildvcs=false -ldflags='-s -w' -o /out/api ./cmd/api
RUN GOBIN=/out go install -ldflags='-s -w' \
    -tags='no_clickhouse no_mssql no_mysql no_sqlite3 no_ydb no_vertica no_libsql' \
    github.com/pressly/goose/v3/cmd/goose@v3.30.2

# Binaire statique, utilisateur non privilégié, aucun shell ni gestionnaire de paquets.
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab AS api
COPY --from=build /out/api /usr/local/bin/studysen-api
ENV APP_ENV=production HTTP_PORT=8080
EXPOSE 8080
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/studysen-api"]

# Exécuté par l'opérateur avec le rôle studysen_migrator, jamais par l'API.
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab AS migrate
COPY --from=build /out/goose /usr/local/bin/goose
COPY migrations /migrations
# Fichiers de déploiement de la même version, extraits par studysen-deploy
# (podman create puis podman cp) : jamais exécutés dans le conteneur.
COPY deploy /bundle/deploy
COPY scripts/roles.sql scripts/database.psql scripts/seed.sql /bundle/scripts/
ENV GOOSE_DRIVER=postgres GOOSE_MIGRATION_DIR=/migrations
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/goose"]
CMD ["up"]
