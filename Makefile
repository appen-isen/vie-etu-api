TOOL_BIN ?= $(CURDIR)/.tools/bin
IAM_EMAIL ?= mailpit
export PATH := $(TOOL_BIN):$(PATH)
COMPOSE = CONTAINER_ENGINE=podman bash scripts/compose.sh -p studysen-dev
GOOSE_TAGS = no_clickhouse no_mssql no_mysql no_sqlite3 no_ydb no_vertica no_libsql

.PHONY: setup up down migrate status run mail seed purge db-shell db-ui context clean reset env
.PHONY: tools build test test-integration test-deploy vet fmt fmt-check lint docs coverage coverage-all security check image

# --- Environnement de développement ---

setup:
	bash scripts/dev-init.sh

# Garantit .env avant tout lancement local. Ne jamais écraser une config existante.
env:
	@test -f .env || bash scripts/dev-init.sh

up:
	$(COMPOSE) config --quiet
	$(COMPOSE) up -d --wait --wait-timeout 60 db
	$(MAKE) migrate

migrate:
	env -i PATH="$$PATH" GOOSE_DRIVER=postgres goose -env=.env -dir=migrations up

status:
	env -i PATH="$$PATH" GOOSE_DRIVER=postgres goose -env=.env -dir=migrations status

down:
	$(COMPOSE) --profile admin --profile mail down

mail:
	$(COMPOSE) --profile mail up -d --wait --wait-timeout 60 mailpit

# Point d'entrée unique du développement : .env, base, migrations, Mailpit, API.
# IAM_EMAIL=smtp make run pour tester le relais SMTP réel (voir la page « IAM, preuve par
# courriel du pilote » de la documentation des mainteneurs).
run: env up mail
	APP_ENV=dev IAM_EMAIL=$(IAM_EMAIL) go run ./cmd/api

seed purge:
	$(COMPOSE) exec -T db sh -ec 'export PGPASSWORD="$$MIGRATOR_PASSWORD"; exec psql -Xqw -v ON_ERROR_STOP=1 -h db -U studysen_migrator -d studysen' < scripts/$@.sql

db-shell:
	$(COMPOSE) exec db psql -U postgres -d studysen

db-ui:
	$(COMPOSE) --profile admin up -d --wait --wait-timeout 60 adminer

# Paire contexte valide pour tester le pilote IAM dans Swagger.
context:
	bash scripts/dev-context.sh

# Réservé au développement local : supprime conteneurs, volumes, .env et artefacts.
clean:
	@test "$${APP_ENV:-dev}" != production || { echo "make clean est réservé au développement" >&2; exit 1; }
	-$(COMPOSE) --profile admin --profile mail down -v --remove-orphans
	rm -f .env coverage.out coverage.integration.out coverage.all.out vie-etu-api

# Repartir de zéro : tout supprimer puis recréer config et base.
reset: clean setup up

# --- Qualité ---

tools:
	GOBIN="$(TOOL_BIN)" go install -tags='$(GOOSE_TAGS)' github.com/pressly/goose/v3/cmd/goose@v3.30.2
	GOBIN="$(TOOL_BIN)" go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0
	GOBIN="$(TOOL_BIN)" go install honnef.co/go/tools/cmd/staticcheck@v0.8.2
	GOBIN="$(TOOL_BIN)" go install golang.org/x/vuln/cmd/govulncheck@v1.11.0
	GOBIN="$(TOOL_BIN)" go install github.com/zricethezav/gitleaks/v8@v8.30.1
	GOBIN="$(TOOL_BIN)" go install github.com/rhysd/actionlint/cmd/actionlint@v1.7.9

build:
	go build ./...

# Images de production (API et migrateur), étiquetées par le commit courant.
VERSION ?= $(shell git rev-parse --short HEAD)
image:
	podman build --target api -t localhost/studysen-api:$(VERSION) .
	podman build --target migrate -t localhost/studysen-migrate:$(VERSION) .

test:
	go test ./...

test-integration:
	bash tests/integration/run.sh

# Scripts serveur (installation, déploiement, sauvegarde) avec des doublures de podman et
# systemctl, et calcul de version de la release sur un dépôt Git jetable.
test-deploy:
	bash tests/deploy/run.sh
	bash tests/deploy/backup.sh
	bash tests/deploy/install.sh
	bash tests/deploy/release-version.sh
	bash tests/deploy/dev.sh

vet:
	go vet ./...

fmt:
	gofmt -w api cmd internal tests

fmt-check:
	@files=$$(gofmt -l .) && { test -z "$$files" || { echo "$$files"; exit 1; }; }

lint:
	golangci-lint run --build-tags=integration ./...
	staticcheck ./...
	staticcheck -tests=false -checks=U1000 ./...
	actionlint

docs:
	go test -count=1 -run '^TestContract' ./tests/httpapi

coverage:
	go test -coverpkg=./... -covermode=atomic -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out

# Les deux profils utilisent les mêmes blocs et compteurs atomiques.
coverage-all: coverage test-integration
	awk 'FNR == 1 && NR > 1 { next } { print }' coverage.out coverage.integration.out > coverage.all.out
	go tool cover -func=coverage.all.out

security:
	go mod verify
	govulncheck ./...
	bash scripts/check-secrets.sh
	bash tests/integration/secrets.sh

check: fmt-check vet build test test-deploy lint coverage security
	go mod tidy -diff
	go test -race ./...
