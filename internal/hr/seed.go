// Package hr holds the HR catalogue a company is born with, exactly as
// internal/documents holds the document catalogue.
//
// The lists are written out a second time in
// db/migrations/20261104101300_seed_hr_for_existing_companies.up.sql, which backfills
// tenants that existed before Phase 3 shipped. The duplication is unavoidable: migrations
// run at process start, before any Go value could be read. When you change one,
// change the other in the same commit.
//
// Nothing here is a legal figure. The pay components are names and flags, the leave
// entitlements are the Construction Industry Act minimums the specification quotes
// in section 7, and a company that pays more edits its own rows.
package hr

// DepartmentSeed is one starting department.
type DepartmentSeed struct {
	Code string
	Name string
}

// SeedDepartments are the six divisions every construction company in this product
// recognises (doc 7). Management is listed even though it holds one or two people:
// a director with no department cannot be shown as the head of one.
func SeedDepartments() []DepartmentSeed {
	return []DepartmentSeed{
		{"MGT", "Management"},
		{"SITE", "Site Operations"},
		{"ENG", "Engineering and Technical"},
		{"FIN", "Finance and Administration"},
		{"PROC", "Procurement and Stores"},
		{"HR", "Human Resources"},
	}
}

// PositionSeed is one starting job title, filed under the department that owns it
// and carrying the pay basis it is normally paid on. The basis is a default for the
// pay-setup form rather than a rule: a mason paid on piecework is a mason still.
type PositionSeed struct {
	Code           string
	Title          string
	DepartmentCode string
	PayBasis       string
}

// SeedPositions are the twenty titles in doc 7. The mix of bases is the point: a
// construction company pays its office monthly, its trades daily, its steel fixers
// and tilers per unit of work and its plant operator by the hour, and all four have
// to work from the first day.
func SeedPositions() []PositionSeed {
	return []PositionSeed{
		{"PRJ_MGR", "Project Manager", "SITE", "monthly_salary"},
		{"SITE_ENG", "Site Engineer", "SITE", "monthly_salary"},
		{"FOREMAN", "Site Foreman / Supervisor", "SITE", "monthly_salary"},
		{"QS", "Quantity Surveyor", "ENG", "monthly_salary"},
		{"LND_SURV", "Land Surveyor", "ENG", "monthly_salary"},
		{"MASON", "Bricklayer / Mason", "SITE", "daily_wage"},
		{"CARPENTER", "Carpenter / Joiner", "SITE", "daily_wage"},
		{"PLUMBER", "Plumber", "SITE", "daily_wage"},
		{"ELECTRICIAN", "Electrician", "SITE", "daily_wage"},
		{"PLASTERER", "Plasterer", "SITE", "daily_wage"},
		{"PAINTER", "Painter", "SITE", "daily_wage"},
		{"STEEL_FIXER", "Steel Fixer", "SITE", "piece_rate"},
		{"TILER", "Tiler", "SITE", "piece_rate"},
		{"MACH_OP", "Machine Operator", "SITE", "hourly"},
		{"DRIVER", "Driver", "SITE", "daily_wage"},
		{"LABOURER", "General Labourer", "SITE", "daily_wage"},
		{"STOREKEEPER", "Storekeeper", "PROC", "monthly_salary"},
		{"SECURITY", "Security Guard", "FIN", "daily_wage"},
		{"ACCOUNTANT", "Accountant", "FIN", "monthly_salary"},
		{"ADMIN", "Administrator", "FIN", "monthly_salary"},
	}
}

// PayGroupSeed is one starting pay calendar.
type PayGroupSeed struct {
	Code         string
	Name         string
	Frequency    string
	PeriodAnchor string
	PayDayOffset int32
}

// SeedPayGroups: office staff monthly, site labour weekly on Monday with the money
// out the next day. A fortnightly group is something a company adds for itself.
func SeedPayGroups() []PayGroupSeed {
	return []PayGroupSeed{
		{"MONTHLY", "Monthly - salaried staff", "monthly", "month_start", 0},
		{"WEEKLY", "Weekly - site labour", "weekly", "week_monday", 1},
	}
}

// PayComponentSeed is one earning or deduction on the payslip. The three flags say
// where the amount lands in the engine: taxable pay, pensionable pay, or neither.
type PayComponentSeed struct {
	Code        string
	Name        string
	Kind        string
	CalcMethod  string
	Taxable     bool
	Pensionable bool
	System      bool
	SortOrder   int32
}

// SeedPayComponents are the fourteen in doc 7. The six system rows are the ones the
// payroll engine writes itself, and they cannot be deleted: the payslip layout and
// the statutory schedules assume they exist.
func SeedPayComponents() []PayComponentSeed {
	return []PayComponentSeed{
		{"BASIC", "Basic pay", "earning", "fixed", true, true, true, 1},
		{"OVERTIME", "Overtime", "earning", "per_hour", true, false, true, 2},
		{"HOUSING", "Housing allowance", "earning", "fixed", true, false, false, 3},
		{"TRANSPORT", "Transport allowance", "earning", "fixed", true, false, false, 4},
		{"SITE_ALLOW", "Site / remote allowance", "earning", "per_day_worked", true, false, false, 5},
		{"PER_DIEM", "Subsistence (per diem)", "earning", "per_day_worked", true, false, false, 6},
		{"TOOL_ALLOW", "Tool allowance", "earning", "fixed", true, false, false, 7},
		{"BONUS", "Bonus", "earning", "manual", true, false, false, 8},
		{"LEAVE_PAY", "Leave payout", "earning", "manual", true, false, true, 9},
		{"PAYE", "PAYE", "deduction", "manual", false, false, true, 10},
		{"EE_PENSION", "Employee pension", "deduction", "manual", false, false, true, 11},
		{"LOAN_REPAY", "Loan repayment", "deduction", "manual", false, false, true, 12},
		{"ADVANCE_REPAY", "Salary advance repayment", "deduction", "manual", false, false, true, 13},
		{"ER_PENSION", "Employer pension", "employer_cost", "manual", false, false, true, 14},
	}
}

// LeaveTypeSeed is one leave rule. Money-shaped fields are strings because they are
// DECIMAL columns and the API must not round them on the way in.
type LeaveTypeSeed struct {
	Code              string
	Name              string
	IsPaid            bool
	PayPercent        string
	EntitlementDays   string // "" when the type has no entitlement to grant
	EntitlementRule   string
	Accrual           string
	MinServiceMonths  int32  // 0 means no qualifying period
	CarryOverMaxDays  string // "" when nothing carries over
	CountWeekends     bool
	RequiresDocument  bool
	DocumentAfterDays int32  // 0 when a note is not demanded
	GenderRestriction string // "" when open to everyone
	Statutory         bool
	SortOrder         int32
}

// SeedLeaveTypes are the eight types in doc 7. ANNUAL is the only entitlement the
// engine recalculates per person: by_work_week means 15 days for a five-day week and
// 18 for a six-day week, read off the contract, so the 15.00 here is the floor.
func SeedLeaveTypes() []LeaveTypeSeed {
	return []LeaveTypeSeed{
		{"ANNUAL", "Annual leave", true, "100.00", "15.00", "by_work_week", "monthly", 12, "5.00", false, false, 0, "", true, 1},
		{"SICK_FULL", "Sick leave (full pay)", true, "100.00", "28.00", "fixed", "annual", 12, "", false, true, 2, "", true, 2},
		{"SICK_HALF", "Sick leave (half pay)", true, "50.00", "33.00", "fixed", "annual", 0, "", false, true, 0, "", true, 3},
		{"MATERNITY", "Maternity leave", true, "100.00", "56.00", "fixed", "none", 0, "", true, false, 0, "female", true, 4},
		{"PATERNITY", "Paternity leave", true, "100.00", "3.00", "fixed", "none", 0, "", false, false, 0, "male", false, 5},
		{"COMPASSIONATE", "Compassionate leave", true, "100.00", "3.00", "fixed", "none", 0, "", false, false, 0, "", false, 6},
		{"STUDY", "Study / exam leave", true, "100.00", "5.00", "fixed", "none", 0, "", false, false, 0, "", false, 7},
		{"UNPAID", "Unpaid leave", false, "0.00", "", "none", "none", 0, "", false, false, 0, "", false, 8},
	}
}

// DocumentTypeSeed is one of the HR document types a company is born with (doc 5.9).
// They live here rather than in internal/documents because Phase 2's catalogue is
// construction paperwork and these are personnel files, but the shape is the same so
// the same insert statement serves both.
type DocumentTypeSeed struct {
	Code             string
	Name             string
	Category         string
	Prefix           string
	RequiresApproval bool
	RequiresExpiry   bool
	SortOrder        int32
}

// SeedDocumentTypes are the seven types from doc 5.9, continuing the Phase 2 sort
// order so the settings screen lists construction documents first and personnel
// files after them. Every one of them is filed restricted: that is a property of the
// kind of paper, not a choice the uploader gets to make (doc 12).
func SeedDocumentTypes() []DocumentTypeSeed {
	return []DocumentTypeSeed{
		{"EMP_CONTRACT", "Employment contract", "commercial", "ECT", true, false, 22},
		{"OFFER_LETTER", "Offer letter", "commercial", "OFL", false, false, 23},
		{"NATIONAL_ID", "National ID copy", "compliance", "NID", false, true, 24},
		{"QUALIFICATION", "Qualification / trade certificate", "compliance", "QUA", false, true, 25},
		{"MEDICAL", "Medical fitness certificate", "compliance", "MED", false, true, 26},
		{"DISCIPLINARY", "Disciplinary record", "admin", "DSC", false, false, 27},
		{"CV", "Curriculum vitae", "admin", "CVD", false, false, 28},
	}
}

// HRFolderName is the restricted place staff files live from the first upload. It is
// hung under the company's document root, which Phase 2 already created.
const HRFolderName = "HR (restricted) - personnel files"

// Pay basis values, repeated as Go constants because the pay-setup form validates
// against them and the CHECK constraint in 20261104100400_hr_contracts_and_pay.sql
// is the same list. A basis that is not here cannot be saved.
const (
	BasisMonthlySalary = "monthly_salary"
	BasisDailyWage     = "daily_wage"
	BasisHourly        = "hourly"
	BasisPieceRate     = "piece_rate"
	BasisTaskBased     = "task_based"
)

func ValidPayBasis(basis string) bool {
	switch basis {
	case BasisMonthlySalary, BasisDailyWage, BasisHourly, BasisPieceRate, BasisTaskBased:
		return true
	}
	return false
}

// PayBases is the same five in the order a form should list them: the fixed ones
// first, because that is how a construction company's staff file is ordered, with the
// work-measured ones after. It exists so an error message and the validator can never
// disagree about what is allowed.
func PayBases() []string {
	return []string{BasisMonthlySalary, BasisDailyWage, BasisHourly, BasisPieceRate, BasisTaskBased}
}

// BasisNeedsRate reports whether a pay setup on this basis must carry a base rate.
// Piece-rate and task-based pay come from the approved work items instead, and the
// CHECK constraint in employee_pay_setups refuses a rate on those two rather than
// letting the engine add it to a total that already counted the pieces.
func BasisNeedsRate(basis string) bool {
	switch basis {
	case BasisMonthlySalary, BasisDailyWage, BasisHourly:
		return true
	}
	return false
}

// Pay frequency values (employee_pay_setups.pay_frequency and pay_groups.frequency).
var ValidFrequencies = []string{"monthly", "fortnightly", "weekly", "per_task"}

func ValidFrequency(frequency string) bool {
	for _, f := range ValidFrequencies {
		if f == frequency {
			return true
		}
	}
	return false
}

// Worker types employees.CHECK allows.
var ValidWorkerTypes = []string{
	"permanent", "fixed_term", "casual", "seasonal", "apprentice", "contractor",
}

func ValidWorkerType(workerType string) bool {
	for _, t := range ValidWorkerTypes {
		if t == workerType {
			return true
		}
	}
	return false
}

// Contract types employment_contracts.CHECK allows. A contract type is not the same
// thing as a worker type: somebody can be a permanent employee on a probationary
// contract, and the two columns answer different questions - what they are, and what
// they signed.
var ValidContractTypes = []string{
	"permanent", "fixed_term", "casual", "probation", "piecework", "task",
}

func ValidContractType(contractType string) bool {
	for _, t := range ValidContractTypes {
		if t == contractType {
			return true
		}
	}
	return false
}

// Employee statuses. 'inactive' is for a record that should not be pickable any more
// without being read as somebody who left, which is a thing a terminated employee
// always was.
var ValidEmployeeStatuses = []string{"active", "on_leave", "suspended", "terminated", "inactive"}

func ValidEmployeeStatus(status string) bool {
	for _, s := range ValidEmployeeStatuses {
		if s == status {
			return true
		}
	}
	return false
}

// Pay component kinds and calculation methods, as the CHECK constraints in
// pay_components spell them.
var (
	ValidComponentKinds = []string{"earning", "deduction", "employer_cost", "benefit"}
	ValidCalcMethods    = []string{"fixed", "percent_of_basic", "per_day_worked", "per_hour", "manual"}
)

func ValidComponentKind(kind string) bool {
	for _, k := range ValidComponentKinds {
		if k == kind {
			return true
		}
	}
	return false
}

func ValidCalcMethod(method string) bool {
	for _, m := range ValidCalcMethods {
		if m == method {
			return true
		}
	}
	return false
}

// Leave type rules, as the CHECK constraints in leave_types spell them.
//
// by_work_week is the one rule where annual_entitlement_days is only a floor rather
// than the answer: it means the engine reads the contract (15 working days for a
// five-day week, 18 for a six-day one), so a company that raises the figure is
// extending the statutory grant and one that leaves it at 15 is not necessarily
// short-changing a six-day worker.
var (
	ValidEntitlementRules   = []string{"fixed", "by_work_week", "none"}
	ValidAccruals           = []string{"annual", "monthly", "none"}
	ValidGenderRestrictions = []string{"male", "female"}
)

func ValidEntitlementRule(rule string) bool {
	for _, r := range ValidEntitlementRules {
		if r == rule {
			return true
		}
	}
	return false
}

func ValidAccrual(accrual string) bool {
	for _, a := range ValidAccruals {
		if a == accrual {
			return true
		}
	}
	return false
}

func ValidGenderRestriction(gender string) bool {
	for _, g := range ValidGenderRestrictions {
		if g == gender {
			return true
		}
	}
	return false
}

// SeedLeaveType finds the platform's own rule for a code, which is where a statutory
// type's floor comes from. It is a lookup rather than a hardcoded table so the seed
// list stays the single place the Act is written down.
func SeedLeaveType(code string) (LeaveTypeSeed, bool) {
	for _, seed := range SeedLeaveTypes() {
		if seed.Code == code {
			return seed, true
		}
	}
	return LeaveTypeSeed{}, false
}
