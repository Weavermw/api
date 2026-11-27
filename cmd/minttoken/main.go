// Command minttoken is a development-only helper: it prints an access token for the
// seeded admin so the API can be smoke-tested from a shell without going through the
// desktop login screen. It changes nothing in the database. Delete it when the work is
// done.
package main

import (
	"database/sql"
	"fmt"
	"os"
	"time"

	"github.com/caarlos0/env/v11"
	_ "github.com/go-sql-driver/mysql"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

type cfg struct {
	Host     string `env:"DB_HOST" envDefault:"localhost"`
	Port     string `env:"DB_PORT" envDefault:"3306"`
	User     string `env:"DB_USER"`
	Password string `env:"DB_PASSWORD"`
	Name     string `env:"DB_NAME"`
	Secret   string `env:"JWT_SECRET"`
}

func main() {
	email := "admin@buildflow.com"
	if len(os.Args) > 1 {
		email = os.Args[1]
	}

	var c cfg
	if err := env.Parse(&c); err != nil {
		panic(err)
	}
	dsn := fmt.Sprintf("%s:%s@tcp(%s:%s)/%s?parseTime=true", c.User, c.Password, c.Host, c.Port, c.Name)
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		panic(err)
	}
	defer db.Close()

	var userID, companyID, memberStatus []byte
	err = db.QueryRow(`
		SELECT u.public_id, c.public_id, m.status
		FROM users u
		JOIN company_members m ON m.user_id = u.id
		JOIN companies c ON c.id = m.company_id
		WHERE u.email = ?
		ORDER BY m.created_at
		LIMIT 1`, email).Scan(&userID, &companyID, &memberStatus)
	if err != nil {
		panic(err)
	}

	claims := jwt.MapClaims{
		"sub":    uuid.Must(uuid.FromBytes(userID)).String(),
		"cid":    uuid.Must(uuid.FromBytes(companyID)).String(),
		"sid":    uuid.New().String(),
		"iat":    time.Now().Unix(),
		"exp":    time.Now().Add(4 * time.Hour).Unix(),
		"iss":    "buildflow",
		"_notes": "development smoke-test token",
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString([]byte(c.Secret))
	if err != nil {
		panic(err)
	}
	fmt.Print(signed)
}
