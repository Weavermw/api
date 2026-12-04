// Command seedemployees fills a company with ~100 demo employees for development
// and demos. It is NOT a migration: run it on demand against a chosen company.
//
// Usage: go run ./cmd/seedemployees <company_id>
// If company_id is omitted, the first company in the database is used.
// Re-running is safe-ish: it skips employee numbers that already exist.
package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"fmt"
	"math/big"
	"os"
	"time"

	"github.com/caarlos0/env/v11"
	_ "github.com/go-sql-driver/mysql"
	"github.com/joho/godotenv"
)

type cfg struct {
	Host     string `env:"DB_HOST" envDefault:"localhost"`
	Port     string `env:"DB_PORT" envDefault:"3307"`
	User     string `env:"DB_USER"`
	Password string `env:"DB_PASSWORD"`
	Name     string `env:"DB_NAME"`
}

var firstNames = []string{
	"Thokozani", "Gift", "Chimwemwe", "Tendai", "Memory", "Blessings", "Kelvin",
	"Tamanda", "Precious", "Lovemore", "Ruth", "Agness", "Esnart", "Mayeso",
	"Wezi", "Hadassah", "Tapiwa", "Rutendo", "Kudakwashe", "Tatenda", "Nyasha",
	"Ropafadzo", "Tinotenda", "Takunda", "Rumbi", "Shamiso", "Tadiwanashe",
	"Anesu", "Tanaka", "Kundai", "Rudo", "Munashe", "Paidamoyo", "Tawanda",
	"Simbarashe", "Farai", "Tinashe", "Rutendo", "Kundai", "Tatenda", "Nyasha",
	"Ropafadzo", "Tinotenda", "Takunda", "Rumbi", "Shamiso", "Tadiwanashe",
	"Anesu", "Tanaka", "Kundai", "Rudo", "Munashe", "Paidamoyo", "Tawanda",
}

var lastNames = []string{
	"Kussaini", "Banda", "Phiri", "Nkhoma", "Chinula", "Tembo", "Mwale",
	"Zulu", "Mumba", "Sakala", "Ngwira", "Kachindamoto", "Mhone", "Chirwa",
	"Kachepa", "Mwale", "Nkhata", "Chibambo", "Moyo", "Daka", "Somanje",
	"Chalira", "Kalua", "Mtambo", "Sichinga", "Bvumbwe", "Gondwe", "Lungu",
	"Maseko", "Ndhlovu", "Shumba", "Tshuma", "Dube", "Ncube", "Sibanda",
	"Moyo", "Chikafu", "Mukonka", "Phiri", "Banda", "Tembo", "Zulu", "Kachere",
}

// positionsByDept mirrors internal/hr/seed.go SeedPositions, grouped by the
// department code that owns each title.
var positionsByDept = map[string][]string{
	"MGT":  {"PRJ_MGR"},
	"SITE": {"SITE_ENG", "FOREMAN", "MASON", "CARPENTER", "PLUMBER", "ELECTRICIAN", "PLASTERER", "PAINTER", "STEEL_FIXER", "TILER", "MACH_OP", "DRIVER", "LABOURER"},
	"ENG":  {"QS", "LND_SURV"},
	"FIN":  {"STOREKEEPER", "SECURITY", "ACCOUNTANT", "ADMIN"},
	"PROC": {"STOREKEEPER"},
	"HR":   {"ADMIN"},
}

// officeWorkerTypes for non-site departments; site staff skew casual/contractor.
var officeTypes = []string{"permanent", "permanent", "fixed_term", "contractor"}
var siteTypes = []string{"casual", "casual", "casual", "contractor", "permanent", "fixed_term"}

func pick(list []string) string {
	n, _ := rand.Int(rand.Reader, big.NewInt(int64(len(list))))
	return list[n.Int64()]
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

	// Resolve company: arg is company id; default = first company.
	var companyID uint64
	if len(os.Args) > 1 {
		fmt.Sscanf(os.Args[1], "%d", &companyID)
	}
	if companyID == 0 {
		if err := db.QueryRowContext(ctx, "SELECT id FROM companies ORDER BY id LIMIT 1").Scan(&companyID); err != nil {
			panic("no company found: " + err.Error())
		}
	}
	fmt.Println("Seeding company_id", companyID)

	contractsOnly := len(os.Args) > 2 && os.Args[2] == "contracts"

	// Resolve department + position IDs by code for this company.
	deptIDs := map[string]uint64{}
	rows, err := db.QueryContext(ctx,
		"SELECT id, code FROM departments WHERE company_id = ?", companyID)
	if err != nil {
		panic(err)
	}
	for rows.Next() {
		var id uint64
		var code string
		_ = rows.Scan(&id, &code)
		deptIDs[code] = id
	}
	rows.Close()

	posIDs := map[string]struct {
		id   uint64
		dept string
	}{}
	prows, err := db.QueryContext(ctx,
		`SELECT p.id, p.code, d.code FROM job_positions p
		 JOIN departments d ON d.company_id = p.company_id AND d.id = p.department_id
		 WHERE p.company_id = ?`, companyID)
	if err != nil {
		panic(err)
	}
	for prows.Next() {
		var id uint64
		var code, dept string
		_ = prows.Scan(&id, &code, &dept)
		posIDs[code] = struct {
			id   uint64
			dept string
		}{id, dept}
	}
	prows.Close()

	// Next free employee number.
	var maxNum int
	_ = db.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(CAST(SUBSTRING_INDEX(employee_number,'-',-1) AS UNSIGNED)),0)
		 FROM employees WHERE company_id = ? AND employee_number LIKE 'EMP-%'`,
		companyID).Scan(&maxNum)
	num := maxNum

	// ~100 employees: every department gets its office staff (1-2 each), then
	// the rest are site crew skewed to SITE positions and casual/contractor.
	type target struct {
		dept     string
		position string
		site     bool
	}
	var plan []target
	for dept, codes := range positionsByDept {
		for _, pc := range codes {
			plan = append(plan, target{dept: dept, position: pc, site: dept == "SITE"})
		}
	}
	// Pad to ~100: mostly SITE positions, a few others.
	for len(plan) < 100 {
		dept := "SITE"
		if r, _ := rand.Int(rand.Reader, big.NewInt(10)); r.Int64() < 2 {
			dept = pick([]string{"ENG", "FIN", "PROC", "HR", "MGT"})
		}
		codes := positionsByDept[dept]
		plan = append(plan, target{dept: dept, position: pick(codes), site: dept == "SITE"})
	}

	if contractsOnly {
		backfillContracts(ctx, db, companyID)
		return
	}

	inserted, skipped := 0, 0
	for i, t := range plan {
		pos, ok := posIDs[t.position]
		if !ok {
			skipped++
			continue
		}
		deptID, ok2 := deptIDs[t.dept]
		if !ok2 {
			deptID = 0
		}
		num++
		empNo := fmt.Sprintf("EMP-%04d", num)
		first := pick(firstNames)
		last := pick(lastNames)
		gender := pick([]string{"male", "female"})
		wtype := pick(officeTypes)
		if t.site {
			wtype = pick(siteTypes)
		}
		hire := time.Now().AddDate(0, -int(i%24)-1, -int(i%28)).Format("2006-01-02")
		phone := fmt.Sprintf("+26588%07d", 1000000+i)
		email := sql.NullString{}
		if wtype == "permanent" || wtype == "fixed_term" {
			email = sql.NullString{String: fmt.Sprintf("%s.%s%d@example.com", first, last, i), Valid: true}
		}

		pub := make([]byte, 16)
		_, _ = rand.Read(pub)
		pub[6] = (pub[6] & 0x0f) | 0x40
		pub[8] = (pub[8] & 0x3f) | 0x80

		// Idempotent: reuse an existing employee with this number so re-runs
		// only backfill missing contracts instead of duplicating staff.
		var empID int64
		var existingHire string
		err := db.QueryRowContext(ctx,
			`SELECT id, DATE_FORMAT(hire_date,'%Y-%m-%d') FROM employees
			 WHERE company_id = ? AND employee_number = ?`, companyID, empNo).Scan(&empID, &existingHire)
		if err == nil {
			hire = existingHire
			skipped++
		} else {
			res, err := db.ExecContext(ctx, `INSERT INTO employees
				(public_id, company_id, employee_number, first_name, last_name, gender,
				 phone, email, department_id, position_id, worker_type, status, hire_date)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'active', ?)`,
				pub, companyID, empNo, first, last, gender,
				phone, email, nullInt64(deptID), nullInt64(pos.id), wtype, hire)
			if err != nil {
				fmt.Printf("skip %s: %v\n", empNo, err)
				skipped++
				continue
			}
			empID, _ = res.LastInsertId()
			inserted++
		}

		// One active contract per employee that has none yet.
		var existingCon int
		_ = db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM employment_contracts WHERE company_id = ? AND employee_id = ?`,
			companyID, empID).Scan(&existingCon)
		if existingCon > 0 {
			continue
		}
		ctype := map[string]string{
			"permanent": "permanent", "fixed_term": "fixed_term",
			"casual": "casual", "contractor": "task",
			"seasonal": "fixed_term", "apprentice": "probation",
		}[wtype]
		if ctype == "" {
			ctype = "permanent"
		}
		var endDate, probation any
		if ctype == "fixed_term" {
			endDate = time.Now().AddDate(1, 0, 0).Format("2006-01-02")
		}
		if ctype == "permanent" {
			probation = time.Now().AddDate(0, 3, 0).Format("2006-01-02")
		}
		conPub := make([]byte, 16)
		_, _ = rand.Read(conPub)
		conPub[6] = (conPub[6] & 0x0f) | 0x40
		conPub[8] = (conPub[8] & 0x3f) | 0x80
		conNo := "CON-" + empNo[4:] // CON-<employee suffix> — unique per employee
		weekDays := 5
		if t.site {
			weekDays = 6
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO employment_contracts
			(public_id, company_id, employee_id, contract_number, contract_type,
			 position_id, department_id, start_date, end_date, probation_end_date,
			 work_week_days, standard_weekly_hours, standard_daily_hours,
			 notice_period_value, notice_period_unit, status)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'active')`,
			conPub, companyID, empID, conNo, ctype,
			nullInt64(pos.id), nullInt64(deptID), hire, endDate, probation,
			weekDays, "45.00", "9.00", 1, "months"); err != nil {
			fmt.Printf("  contract skip %s: %v\n", empNo, err)
		}
	}
	fmt.Printf("Done: %d employees inserted, %d skipped\n", inserted, skipped)
}

func nullInt64(v uint64) any {
	if v == 0 {
		return nil
	}
	return v
}

// backfillContracts creates an active contract for every employee in the
// company that has none, using the employee's own department, position,
// worker type and hire date.
func backfillContracts(ctx context.Context, db *sql.DB, companyID uint64) {
	rows, err := db.QueryContext(ctx, `
		SELECT e.id, e.employee_number, e.worker_type, e.hire_date,
		       e.department_id, e.position_id, d.code AS dept_code
		FROM employees e
		LEFT JOIN departments d ON d.company_id = e.company_id AND d.id = e.department_id
		WHERE e.company_id = ?
		  AND NOT EXISTS (SELECT 1 FROM employment_contracts c
		                  WHERE c.company_id = e.company_id AND c.employee_id = e.id)`,
		companyID)
	if err != nil {
		panic(err)
	}
	type emp struct {
		id, deptID, posID uint64
		num, wtype, hire  string
		deptCode          string
	}
	var emps []emp
	for rows.Next() {
		var e emp
		var deptID, posID sql.NullInt64
		var deptCode sql.NullString
		var hire time.Time
		if err := rows.Scan(&e.id, &e.num, &e.wtype, &hire, &deptID, &posID, &deptCode); err != nil {
			panic(err)
		}
		e.hire = hire.Format("2006-01-02")
		e.deptCode = deptCode.String
		e.deptID = uint64(deptID.Int64)
		e.posID = uint64(posID.Int64)
		emps = append(emps, e)
	}
	rows.Close()

	made := 0
	for _, e := range emps {
		ctype := map[string]string{
			"permanent": "permanent", "fixed_term": "fixed_term",
			"casual": "casual", "contractor": "task",
			"seasonal": "fixed_term", "apprentice": "probation",
		}[e.wtype]
		if ctype == "" {
			ctype = "permanent"
		}
		var endDate, probation any
		if ctype == "fixed_term" {
			endDate = time.Now().AddDate(1, 0, 0).Format("2006-01-02")
		}
		if ctype == "permanent" {
			probation = time.Now().AddDate(0, 3, 0).Format("2006-01-02")
		}
		conPub := make([]byte, 16)
		_, _ = rand.Read(conPub)
		conPub[6] = (conPub[6] & 0x0f) | 0x40
		conPub[8] = (conPub[8] & 0x3f) | 0x80
		suffix := e.num
		if len(suffix) > 4 && suffix[:4] == "EMP-" {
			suffix = suffix[4:]
		}
		weekDays := 5
		if e.deptCode == "SITE" {
			weekDays = 6
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO employment_contracts
			(public_id, company_id, employee_id, contract_number, contract_type,
			 position_id, department_id, start_date, end_date, probation_end_date,
			 work_week_days, standard_weekly_hours, standard_daily_hours,
			 notice_period_value, notice_period_unit, status)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'active')`,
			conPub, companyID, e.id, "CON-"+suffix, ctype,
			nullInt64(e.posID), nullInt64(e.deptID), e.hire, endDate, probation,
			weekDays, "45.00", "9.00", 1, "months"); err != nil {
			fmt.Printf("  contract skip %s: %v\n", e.num, err)
			continue
		}
		made++
	}
	fmt.Printf("Contracts backfilled: %d\n", made)
}
