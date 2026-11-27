// Package numbering turns a document type's number format into the next document
// number, exactly as doc 5 of the Phase 2 specification describes it.
//
// It holds no state: the counter lives in document_sequences and is bumped by the
// caller inside the create transaction. What lives here is the vocabulary of
// tokens, the rules that make a format safe to save, and the period key that
// decides when the counter starts again.
package numbering

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Token names. {CO} reads company_settings.company_code and {FY} reads
// company_settings.fiscal_year_start_month, so both are passed in rather than
// looked up here.
const (
	TokenPrefix    = "{PREFIX}"
	TokenCompany   = "{CO}"
	TokenYear      = "{YYYY}"
	TokenYearShort = "{YY}"
	TokenMonth     = "{MM}"
	TokenFiscal    = "{FY}"
	TokenProject   = "{PROJ}"
)

// seqPattern matches {SEQ:n} with n between 1 and 9 digits wide.
var seqPattern = regexp.MustCompile(`^\{SEQ:([1-9])\}$`)

var (
	ErrFormatEmpty        = errors.New("number format is empty")
	ErrNoSequence         = errors.New("number format must contain a {SEQ:n} token")
	ErrYearMissing        = errors.New("a yearly format must contain {YYYY}, {YY} or {FY}, or two years would repeat a number")
	ErrMonthlyIncomplete  = errors.New("a monthly format must contain a year token and {MM}, or two months would repeat a number")
	ErrUnknownToken       = errors.New("number format contains an unknown token")
	ErrLowercaseToken     = errors.New("number format tokens must be upper case")
	ErrPrefixInvalid      = errors.New("prefix must be 2 to 6 letters or digits")
	ErrCompanyCodeInvalid = errors.New("company code must be 1 to 10 letters or digits")
	ErrNoCompanyCode      = errors.New("this number format uses {CO} but the company has no company code set")
	ErrProjectUnavailable = errors.New("{PROJ} needs project codes, which arrive with the projects module")
)

// Vars is everything a format can ask for.
type Vars struct {
	Prefix      string
	CompanyCode string
	// Time is the moment of issuance. The caller passes it already in the
	// company's time zone, because a document filed at 11 pm on 31 December
	// belongs to that year, not to the UTC one (doc 5.3).
	Time time.Time
	// Seq is the counter value the caller just reserved.
	Seq uint64
	// FiscalYearStartMonth is 1 to 12; anything else is treated as January.
	FiscalYearStartMonth int
	// Project is only set once the projects module exists.
	Project string
}

// Period keys. A never-resetting type shares one counter.
const PeriodAll = "ALL"

// Render substitutes every token in format. An unknown or malformed token is an
// error rather than literal text, so a typo in a format can never end up printed
// on a certificate. Validation is what normally prevents this.
func Render(format string, v Vars) (string, error) {
	if strings.TrimSpace(format) == "" {
		return "", ErrFormatEmpty
	}

	out := format
	if idx := strings.IndexByte(out, '{'); idx >= 0 {
		if end := strings.IndexByte(out[idx:], '}'); end < 0 {
			return "", fmt.Errorf("%w: unclosed brace in %q", ErrUnknownToken, format)
		}
	}

	// Sequence first, because {SEQ:n} is the only token with an argument.
	seqToken := seqTokenIn(format)
	if seqToken == "" {
		return "", ErrNoSequence
	}
	width, err := seqWidth(seqToken)
	if err != nil {
		return "", err
	}
	out = strings.ReplaceAll(out, seqToken, pad(v.Seq, width))

	replacements := []struct {
		token   string
		value   string
		missing error
	}{
		{TokenPrefix, v.Prefix, nil},
		{TokenCompany, strings.ToUpper(strings.TrimSpace(v.CompanyCode)), ErrNoCompanyCode},
		{TokenYear, v.Time.Format("2006"), nil},
		{TokenYearShort, v.Time.Format("06"), nil},
		{TokenMonth, v.Time.Format("01"), nil},
		{TokenFiscal, FiscalYearLabel(v.Time, v.FiscalYearStartMonth), nil},
		{TokenProject, v.Project, ErrProjectUnavailable},
	}

	for _, r := range replacements {
		if !strings.Contains(out, r.token) {
			continue
		}
		if r.value == "" {
			if r.missing != nil {
				return "", r.missing
			}
			return "", fmt.Errorf("%w: %s has no value", ErrUnknownToken, r.token)
		}
		out = strings.ReplaceAll(out, r.token, r.value)
	}

	if rest := leftoverBraces(out); rest != "" {
		return "", fmt.Errorf("%w: %s", ErrUnknownToken, rest)
	}

	return out, nil
}

// seqTokenIn returns the {SEQ:n} token present in format, or "".
func seqTokenIn(format string) string {
	for _, token := range allBraces(format) {
		if seqPattern.MatchString(token) {
			return token
		}
	}
	return ""
}

func seqWidth(token string) (int, error) {
	m := seqPattern.FindStringSubmatch(token)
	if m == nil {
		return 0, fmt.Errorf("%w: %s", ErrNoSequence, token)
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return 0, fmt.Errorf("%w: %s", ErrNoSequence, token)
	}
	return n, nil
}

// pad renders n with at least `width` digits. A company that numbers past 9999 in
// a {SEQ:4} format gets 10000 rather than a truncated number, because silently
// losing a digit would create a duplicate.
func pad(n uint64, width int) string {
	s := strconv.FormatUint(n, 10)
	if len(s) >= width {
		return s
	}
	return strings.Repeat("0", width-len(s)) + s
}

// bracePattern finds every {...} group in a string.
var bracePattern = regexp.MustCompile(`\{[^{}]*\}`)

func allBraces(s string) []string {
	return bracePattern.FindAllString(s, -1)
}

// leftoverBraces reports the first unknown token, or "" when none is left.
func leftoverBraces(s string) string {
	for _, token := range allBraces(s) {
		if !isKnownToken(token) {
			return token
		}
	}
	return ""
}

func isKnownToken(token string) bool {
	switch token {
	case TokenPrefix, TokenCompany, TokenYear, TokenYearShort, TokenMonth, TokenFiscal, TokenProject:
		return true
	}
	return seqPattern.MatchString(token)
}

// PeriodKey decides which counter row a document draws from, so a yearly type
// restarts at 0001 in January and a monthly one every month (doc 5.3). The reset
// value comes from document_types.sequence_reset.
func PeriodKey(reset string, t time.Time) (string, error) {
	switch reset {
	case "never":
		return PeriodAll, nil
	case "yearly":
		return t.Format("2006"), nil
	case "monthly":
		return t.Format("2006-01"), nil
	default:
		return "", fmt.Errorf("unknown sequence reset %q", reset)
	}
}

// FiscalYearLabel renders the financial year a date falls in, as "2026/27" when
// the year starts in July. Malawian companies in this product default to a July
// start, and a Southern-hemisphere fiscal year is normally labelled by the year it
// begins in.
func FiscalYearLabel(t time.Time, startMonth int) string {
	if startMonth < 1 || startMonth > 12 {
		startMonth = 1
	}
	year := t.Year()
	if int(t.Month()) < startMonth {
		year--
	}
	return fmt.Sprintf("%d/%02d", year, (year+1)%100)
}

// ValidateFormat checks a format before it is saved. A format that is saveable but
// unrenderable is worse than one that is refused: it would only be discovered when
// somebody tries to file a document (doc 5.2).
func ValidateFormat(format, reset string) error {
	if strings.TrimSpace(format) == "" {
		return ErrFormatEmpty
	}

	// {SEQ:n} with n of two digits, or a stray space inside the braces, is the
	// common mistake, so it is reported before anything else.
	if seqTokenIn(format) == "" {
		if strings.Contains(strings.ToUpper(format), "{SEQ") {
			return fmt.Errorf("%w: {SEQ:n} needs a width from 1 to 9, for example {SEQ:4}", ErrNoSequence)
		}
		return ErrNoSequence
	}

	for _, token := range allBraces(format) {
		upper := strings.ToUpper(token)
		if !isKnownToken(upper) {
			return fmt.Errorf("%w: %s", ErrUnknownToken, token)
		}
		if token != upper {
			return fmt.Errorf("%w: %s", ErrLowercaseToken, token)
		}
		if token == TokenProject {
			return ErrProjectUnavailable
		}
	}

	hasYear := strings.Contains(format, TokenYear) ||
		strings.Contains(format, TokenYearShort) ||
		strings.Contains(format, TokenFiscal)

	switch reset {
	case "yearly":
		if !hasYear {
			return ErrYearMissing
		}
	case "monthly":
		if !hasYear || !strings.Contains(format, TokenMonth) {
			return ErrMonthlyIncomplete
		}
	case "never":
		// Anything goes: one counter for the life of the company.
	default:
		return fmt.Errorf("unknown sequence reset %q", reset)
	}

	return nil
}

// prefixPattern is the shape a prefix must have: 2 to 6 letters or digits. Digits
// are allowed because a company may want "20" for a 20-year lease register.
var prefixPattern = regexp.MustCompile(`^[A-Z0-9]{2,6}$`)

// NormalisePrefix upper-cases and trims a prefix. Anything that is not a valid
// prefix is left as typed so ValidatePrefix can reject it instead of guessing what
// the person meant.
func NormalisePrefix(raw string) string {
	return strings.ToUpper(strings.TrimSpace(raw))
}

func ValidatePrefix(prefix string) error {
	if !prefixPattern.MatchString(prefix) {
		return ErrPrefixInvalid
	}
	return nil
}

// ValidateCompanyCode matches company_settings.company_code VARCHAR(10).
var companyCodePattern = regexp.MustCompile(`^[A-Z0-9]{1,10}$`)

func ValidateCompanyCode(code string) error {
	if code == "" {
		return nil
	}
	if !companyCodePattern.MatchString(code) {
		return ErrCompanyCodeInvalid
	}
	return nil
}

// NormaliseCompanyCode prepares a code for storage. An empty string stays empty,
// which means "not set" and makes {CO} refuse to render rather than produce a
// number with a hole in it.
func NormaliseCompanyCode(raw string) string {
	return strings.ToUpper(strings.TrimSpace(raw))
}
