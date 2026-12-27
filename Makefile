.PHONY: run test vet fmt lint db-up db-down db-reset

# lance l'api en dev (.env.dev charge automatiquement)
run:
	go run ./cmd/api

# tests unitaires (aucune base reelle requise)
test:
	go test ./...

# lint integre a go : vet + verification du format
vet:
	go vet ./...

fmt:
	gofmt -w .

# lint complet : necessite golangci-lint
#   go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest
lint:
	golangci-lint run ./...

# regenere la spec OpenAPI dans docs/ : necessite swag
#   go install github.com/swaggo/swag/cmd/swag@latest
docs:
	$(shell go env GOPATH)/bin/swag init -g cmd/api/main.go -o docs

# base de donnees locale
db-up:
	podman compose --env-file .env.dev up -d

db-down:
	podman compose --env-file .env.dev down

# repart avec une base vide (supprime le volume)
db-reset:
	podman compose --env-file .env.dev down -v
	podman compose --env-file .env.dev up -d
