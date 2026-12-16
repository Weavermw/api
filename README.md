# Weaver360 Server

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

## Browser authentication

Website and console clients keep access tokens in memory and use an `HttpOnly`,
`SameSite=Lax` refresh cookie scoped to `/v1/auth`. Browser requests must include
credentials and their origins must be listed in `CORS_ALLOWED_ORIGINS`. The
cookie is marked `Secure` outside localhost, so deploy the API behind HTTPS.
Native clients without a browser origin continue to receive refresh tokens in
the JSON response.

Password-reset and email-verification tokens are sent only in their email
links; configure SMTP to enable those flows.
