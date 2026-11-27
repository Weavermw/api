.PHONY: build run run-dev test migrate migrate-up migrate-down sqlc clean

# Build the API server
build:
	go build -o bin/api ./cmd/api

# Run the API server (preserves data)
run:
	go run ./cmd/api

# Run the API server with data reset (for development)
run-dev:
	DROP_TABLES=true go run ./cmd/api

# Run tests
test:
	go test -v ./...

# Run database migrations up
migrate-up:
	goose -dir db/migrations mysql "user:password@tcp(localhost:3306)/buildflow?parseTime=true&loc=UTC" up

# Run database migrations down
migrate-down:
	goose -dir db/migrations mysql "user:password@tcp(localhost:3306)/buildflow?parseTime=true&loc=UTC" down

# Generate sqlc code
sqlc:
	sqlc generate

# Clean build artifacts
clean:
	rm -rf bin/

# Create a new migration (usage: make migrate NAME=create_users_table)
migrate:
	goose -dir db/migrations mysql create $(NAME) sql
