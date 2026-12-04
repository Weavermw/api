// Command tmpsql is a development-only SQL runner used while building Phase 2.
// It reads SQL from argv[1] and prints rows as TSV. Delete it when the work is done.
package main

import (
	"database/sql"
	"fmt"
	"os"
	"strings"

	"github.com/caarlos0/env/v11"
	"github.com/joho/godotenv"
	_ "github.com/go-sql-driver/mysql"
)

type cfg struct {
	Host     string `env:"DB_HOST" envDefault:"localhost"`
	Port     string `env:"DB_PORT" envDefault:"3306"`
	User     string `env:"DB_USER"`
	Password string `env:"DB_PASSWORD"`
	Name     string `env:"DB_NAME"`
}

func main() {
	_ = godotenv.Load()
	raw, err := os.ReadFile(os.Getenv("SQLFILE"))
	if err != nil {
		panic(err)
	}
	var c cfg
	if err := env.Parse(&c); err != nil {
		panic(err)
	}
	dsn := fmt.Sprintf("%s:%s@tcp(%s:%s)/%s?parseTime=true&multiStatements=true", c.User, c.Password, c.Host, c.Port, c.Name)
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		panic(err)
	}
	defer db.Close()

	for _, stmt := range splitStatements(string(raw)) {
		if strings.TrimSpace(stmt) == "" {
			continue
		}
		rows, err := db.Query(stmt)
		if err != nil {
			fmt.Printf("-- ERROR on %q: %v\n", firstLine(stmt), err)
			os.Exit(1)
		}
		cols, _ := rows.Columns()
		fmt.Printf("-- %s\n%s\n", firstLine(stmt), strings.Join(cols, "\t"))
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		for rows.Next() {
			if err := rows.Scan(ptrs...); err != nil {
				fmt.Printf("-- ERROR scanning %q: %v\n", firstLine(stmt), err)
				os.Exit(1)
			}
			out := make([]string, len(cols))
			for i, v := range vals {
				switch t := v.(type) {
				case []byte:
					out[i] = string(t)
				case nil:
					out[i] = "NULL"
				default:
					out[i] = fmt.Sprint(t)
				}
			}
			fmt.Println(strings.Join(out, "\t"))
		}
		if err := rows.Err(); err != nil {
			fmt.Printf("-- ERROR iterating %q: %v\n", firstLine(stmt), err)
			os.Exit(1)
		}
		rows.Close()
	}
}

// firstLine keeps log output readable for multi-line statements.
func firstLine(s string) string {
	if i := strings.IndexAny(s, "\n"); i >= 0 {
		return s[:i] + " ..."
	}
	return s
}

// splitStatements breaks on ';' at the end of a line, which is enough for the
// hand-written checks here and avoids a full SQL parser.
func splitStatements(s string) []string {
	var out []string
	var cur strings.Builder
	for _, line := range strings.Split(s, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "--") {
			continue
		}
		cur.WriteString(line)
		cur.WriteString("\n")
		if strings.HasSuffix(trimmed, ";") {
			out = append(out, strings.TrimSpace(cur.String()))
			cur.Reset()
		}
	}
	if strings.TrimSpace(cur.String()) != "" {
		out = append(out, strings.TrimSpace(cur.String()))
	}
	return out
}
