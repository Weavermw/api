// Command seedusers creates login accounts for a company's employees.
// Password for every account is "password". Names come from the employee
// records; the member role follows the employee's department. Departments
// with fewer than 5 employees are topped up first so every department has
// enough people.
//
// Usage: go run ./cmd/seedusers <company_id>
package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"fmt"
	"os"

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

var firstNames = []string{"Thokozani", "Gift", "Chimwemwe", "Tendai", "Memory", "Blessings", "Kelvin", "Tamanda", "Precious", "Lovemore", "Ruth", "Agness", "Esnart", "Mayeso", "Wezi", "Hadassah", "Tapiwa", "Rutendo", "Kudakwashe", "Tatenda", "Nyasha", "Ropafadzo", "Tinotenda", "Takunda", "Rumbi", "Shamiso", "Tadiwanashe", "Anesu", "Tanaka", "Kundai"}
var lastNames = []string{"Kussaini", "Banda", "Phiri", "Nkhoma", "Chinula", "Tembo", "Mwale", "Zulu", "Mumba", "Sakala", "Ngwira", "Kachindamoto", "Mhone", "Chirwa", "Kachepa", "Nkhata", "Chibambo", "Moyo", "Daka", "Somanje", "Chalira", "Kalua", "Mtambo", "Sichinga", "Bvumbwe", "Gondwe", "Lungu", "Maseko", "Ndhlovu", "Shumba"}

// deptRole maps a department code to the system role its staff sign in with.
var deptRole = map[string]string{
	"MGT": "project_manager", "SITE": "employee", "ENG": "quantity_surveyor",
	"FIN": "accountant", "PROC": "storekeeper", "HR": "hr_manager",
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
		panic("usage: seedusers <company_id>")
	}

	hasher := auth.NewPasswordHasher()
	passwordHash, err := hasher.HashPassword("password")
	if err != nil {
		panic(err)
	}

	// 1. Top up departments to at least 5 employees.
	type dept struct {
		id   uint64
		code string
	}
	var depts []dept
	drows, err := db.QueryContext(ctx,
		"SELECT id, code FROM departments WHERE company_id = ?", companyID)
	if err != nil {
		panic(err)
	}
	for drows.Next() {
		var d dept
		_ = drows.Scan(&d.id, &d.code)
		depts = append(depts, d)
	}
	drows.Close()

	for _, d := range depts {
		var count int
		_ = db.QueryRowContext(ctx,
			"SELECT COUNT(*) FROM employees WHERE company_id = ? AND department_id = ?",
			companyID, d.id).Scan(&count)
		for count < 5 {
			count++
			// Pick any active position in this department for the new hire.
			var posID uint64
			var posCode string
			err := db.QueryRowContext(ctx,
				`SELECT p.id, p.code FROM job_positions p
				 WHERE p.company_id = ? AND p.department_id = ? LIMIT 1`,
				companyID, d.id).Scan(&posID, &posCode)
			if err != nil {
				break
			}
			var maxNum int
			_ = db.QueryRowContext(ctx,
				`SELECT COALESCE(MAX(CAST(SUBSTRING_INDEX(employee_number,'-',-1) AS UNSIGNED)),0)
				 FROM employees WHERE company_id = ? AND employee_number LIKE 'EMP-%'`,
				companyID).Scan(&maxNum)
			empNo := fmt.Sprintf("EMP-%04d", maxNum+1)
			first := firstNames[(maxNum+count)%len(firstNames)]
			last := lastNames[(maxNum*7+count)%len(lastNames)]
			pub := make([]byte, 16)
			_, _ = rand.Read(pub)
			pub[6] = (pub[6] & 0x0f) | 0x40
			pub[8] = (pub[8] & 0x3f) | 0x80
			if _, err := db.ExecContext(ctx, `INSERT INTO employees
				(public_id, company_id, employee_number, first_name, last_name,
				 gender, phone, department_id, position_id, worker_type, status, hire_date)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'active', ?)`,
				pub, companyID, empNo, first, last,
				map[bool]string{true: "male", false: "female"}[maxNum%2 == 0],
				fmt.Sprintf("+26588%07d", maxNum*10+count), d.id, posID,
				map[bool]string{true: "permanent", false: "casual"}[d.code != "SITE"],
				"2025-01-15"); err != nil {
				fmt.Printf("topup skip %s %s: %v\n", d.code, empNo, err)
				continue
			}
			fmt.Printf("topped up %s: %s %s (%s)\n", d.code, first, last, empNo)
		}
	}

	// 2. Create a user + membership for every employee that has none.
	roleIDs := map[string]uint64{}
	rrows, err := db.QueryContext(ctx,
		"SELECT id, code FROM roles WHERE company_id = ?", companyID)
	if err != nil {
		panic(err)
	}
	for rrows.Next() {
		var id uint64
		var code string
		_ = rrows.Scan(&id, &code)
		roleIDs[code] = id
	}
	rrows.Close()

	erows, err := db.QueryContext(ctx, `
		SELECT e.id, e.employee_number, e.first_name, e.last_name, d.code
		FROM employees e
		LEFT JOIN departments d ON d.company_id = e.company_id AND d.id = e.department_id
		WHERE e.company_id = ? AND e.status = 'active'
		  AND e.user_id IS NULL`, companyID)
	if err != nil {
		panic(err)
	}
	type emp struct {
		id                                  uint64
		num, first, last, dept              string
	}
	var emps []emp
	for erows.Next() {
		var e emp
		var dept sql.NullString
		if err := erows.Scan(&e.id, &e.num, &e.first, &e.last, &dept); err != nil {
			panic(err)
		}
		e.dept = dept.String
		emps = append(emps, e)
	}
	erows.Close()

	made, skipped := 0, 0
	for _, e := range emps {
		email := fmt.Sprintf("%s.%s@company15.co.mw",
			lowerAlpha(e.first), lowerAlpha(e.last))
		// Ensure uniqueness against existing users.
		var exists int
		_ = db.QueryRowContext(ctx, "SELECT COUNT(*) FROM users WHERE email = ?", email).Scan(&exists)
		if exists > 0 {
			email = fmt.Sprintf("%s.%s.%s@company15.co.mw",
				lowerAlpha(e.first), lowerAlpha(e.last), e.num[4:])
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
			userPub, email, passwordHash, e.first, e.last)
		if err != nil {
			fmt.Printf("user skip %s: %v\n", email, err)
			skipped++
			continue
		}
		userID, _ := res.LastInsertId()

		roleCode := deptRole[e.dept]
		if roleCode == "" {
			roleCode = "employee"
		}
		roleID, ok := roleIDs[roleCode]
		if !ok {
			roleID = roleIDs["employee"]
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO company_members
			(public_id, company_id, user_id, role_id, status, joined_at)
			VALUES (?, ?, ?, ?, 'active', NOW(6))`,
			memberPub, companyID, userID, roleID); err != nil {
			fmt.Printf("member skip %s: %v\n", email, err)
			skipped++
			continue
		}
		_, _ = db.ExecContext(ctx,
			"UPDATE employees SET user_id = ? WHERE id = ?", userID, e.id)
		made++
	}
	fmt.Printf("Users created: %d, skipped: %d\n", made, skipped)
}

func lowerAlpha(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}
