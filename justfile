default:
    @just --list

api-test:
    cd api && go test -race ./...

api-lint:
    cd api && golangci-lint run ./...
    cd api && golangci-lint fmt --diff

api-generate:
    cd api && go generate ./...
    cd api && go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1 generate

local-up:
    docker compose -f deploy/local/compose.yaml up --build --wait

local-down:
    docker compose -f deploy/local/compose.yaml down
