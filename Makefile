.PHONY: build run run-dev test migrate migrate-up migrate-down migrate-status sqlc clean

# Build the API server
build:
	go build -o bin/api .

# Run the API server (preserves data)
run:
	go run .

# Run the API server with data reset (for development)
run-dev:
	DROP_TABLES=true go run .

# Run tests
test:
	go test -v ./...

# Run database migrations up (uses DB_* env vars / .env)
migrate-up:
	go run ./cmd/migrate up

# Run database migrations down
migrate-down:
	go run ./cmd/migrate down

# Show migration status
migrate-status:
	go run ./cmd/migrate status

# Generate sqlc code
sqlc:
	sqlc generate

# Clean build artifacts
clean:
	rm -rf bin/

# Create a new migration (usage: make migrate NAME=create_users_table)
migrate:
	go run ./cmd/migrate create $(NAME) -ext sql -dir db/migrations
