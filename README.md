# BuildFlow Server

Construction Management System API for Malawi.

## Setup

1. Install dependencies:
```bash
go mod download
```

2. Copy environment variables:
```bash
cp .env.example .env
```

3. Edit `.env` with your database credentials.

4. Run migrations:
```bash
make migrate-up
```

5. Generate sqlc code:
```bash
make sqlc
```

6. Run the server:
```bash
make run
```

## Development

- `make build` - Build the API server
- `make run` - Run the API server
- `make test` - Run tests
- `make sqlc` - Generate sqlc code from queries
- `make migrate-up` - Run database migrations up
- `make migrate-down` - Run database migrations down
- `make migrate-status` - Show applied/pending migrations
- `make migrate NAME=create_users_table` - Create a new `.up.sql`/`.down.sql` migration pair
- Or directly: `go run ./cmd/migrate create -ext sql -dir db/migrations <name>`
- `make clean` - Clean build artifacts
