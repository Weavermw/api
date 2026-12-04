// Command seedroleusers creates one standalone login per role (max 5) for a
// company. These users are NOT linked to employee records. Password for every
// account is "password".
//
// Usage: go run ./cmd/seedroleusers <company_id>
package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"fmt"
	"os"
	"strings"

	"github.com/caarlos0/env/v11"
	_ "github.com/go-sql-driver/mysql"
	"github.com/joho/godotenv"
	"github.com/konzani/buildflow/internal/auth"
)

type cfg struct {
	Host     string `env:"DB_HOST" envDefault:"localhost"`
	Port     string `env:"DB_PORT" envDefault:"3307"`
	User     string `env:"DB_USER"`
	Password string `env:"DB_PASSWORD"`
	Name     string `env:"DB_NAME"`
}

// Friendly names for the common seeded roles; others fall back to the role name.
var roleNames = map[string][2]string{
	"owner":             {"Thokozani", "Kussaini"},
	"admin":             {"Memory", "Banda"},
	"project_manager":   {"Gift", "Phiri"},
	"hr_manager":        {"Chimwemwe", "Nkhoma"},
	"accountant":        {"Tendai", "Chinula"},
	"payroll_officer":   {"Blessings", "Tembo"},
	"quantity_surveyor": {"Kelvin", "Mwale"},
	"storekeeper":       {"Tamanda", "Zulu"},
	"employee":          {"Precious", "Mumba"},
}

func main() {
	_ = godotenv.Load()
	var c cfg
	if err := env.Parse(&c); err != nil {
		panic(err)
	}
	dsn := fmt.Sprintf("%s:%s@tcp(%s:%s)/%s?parseTime=true&multiStatements=true",
		c.User, c.Password, c.Host, c.Port, c.Name)
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		panic(err)
	}
	defer db.Close()
	ctx := context.Background()

	var companyID uint64
	if len(os.Args) > 1 {
		fmt.Sscanf(os.Args[1], "%d", &companyID)
	}
	if companyID == 0 {
		panic("usage: seedroleusers <company_id>")
	}

	hasher := auth.NewPasswordHasher()
	passwordHash, err := hasher.HashPassword("password")
	if err != nil {
		panic(err)
	}

	rows, err := db.QueryContext(ctx,
		"SELECT id, code, name FROM roles WHERE company_id = ? ORDER BY id LIMIT 5",
		companyID)
	if err != nil {
		panic(err)
	}
	type role struct {
		id   uint64
		code string
		name string
	}
	var roles []role
	for rows.Next() {
		var r role
		_ = rows.Scan(&r.id, &r.code, &r.name)
		roles = append(roles, r)
	}
	rows.Close()
	if len(roles) == 0 {
		fmt.Println("no roles found for company")
		return
	}

	made, skipped := 0, 0
	for _, r := range roles {
		pair := roleNames[r.code]
		first, last := pair[0], pair[1]
		if first == "" {
			parts := strings.Fields(r.name)
			if len(parts) > 0 {
				first = parts[0]
			}
			if len(parts) > 1 {
				last = parts[len(parts)-1]
			} else {
				last = "User"
			}
		}
		email := fmt.Sprintf("%s@company%d.co.mw", strings.ToLower(strings.ReplaceAll(r.code, "_", ".")), companyID)

		var exists int
		_ = db.QueryRowContext(ctx, "SELECT COUNT(*) FROM users WHERE email = ?", email).Scan(&exists)
		if exists > 0 {
			fmt.Printf("exists, skip %s (%s)\n", email, r.name)
			skipped++
			continue
		}

		userPub := make([]byte, 16)
		_, _ = rand.Read(userPub)
		userPub[6] = (userPub[6] & 0x0f) | 0x40
		userPub[8] = (userPub[8] & 0x3f) | 0x80
		memberPub := make([]byte, 16)
		_, _ = rand.Read(memberPub)
		memberPub[6] = (memberPub[6] & 0x0f) | 0x40
		memberPub[8] = (memberPub[8] & 0x3f) | 0x80

		res, err := db.ExecContext(ctx, `INSERT INTO users
			(public_id, email, password_hash, first_name, last_name, status, email_verified_at)
			VALUES (?, ?, ?, ?, ?, 'active', NOW(6))`,
			userPub, email, passwordHash, first, last)
		if err != nil {
			fmt.Printf("user skip %s: %v\n", email, err)
			skipped++
			continue
		}
		userID, _ := res.LastInsertId()

		if _, err := db.ExecContext(ctx, `INSERT INTO company_members
			(public_id, company_id, user_id, role_id, status, joined_at)
			VALUES (?, ?, ?, ?, 'active', NOW(6))`,
			memberPub, companyID, userID, r.id); err != nil {
			fmt.Printf("member skip %s: %v\n", email, err)
			skipped++
			continue
		}
		fmt.Printf("created %s %s <%s> role=%s\n", first, last, email, r.code)
		made++
	}
	fmt.Printf("Users created: %d, skipped: %d\n", made, skipped)
}
