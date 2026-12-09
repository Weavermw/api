package documents

import (
	"encoding/json"
	"fmt"
)

// The catalogue every company is born with (doc 7).
//
// This list is also written out literally in
// db/migrations/20261101120600_seed_document_types_and_folders.up.sql, which
// backfills companies that existed before Phase 2 shipped. The duplication cannot
// be avoided: migrations run at process start, before any Go value could be read.
// When you change one, change the other, in the same commit.

// DefaultNumberFormat is what a new type gets when a company has not chosen its
// own. The user picked this shape for phase 2: CON-2026-0007.
const DefaultNumberFormat = "{PREFIX}-{YYYY}-{SEQ:4}"

// DefaultSequenceReset matches the format above: the counter starts again in
// January.
const DefaultSequenceReset = "yearly"

// DefaultReminderDays are the warning points for a document that expires, and the
// migration seeds the same array for every expiry type (doc 6.3).
var DefaultReminderDays = []int{90, 60, 30, 7}

// EmptyReminderDays is the JSON the catalogue columns want for a type that warns
// nobody. A JSON column cannot be given an empty string, and the driver turns a
// nil slice into one, so "none" is always an empty array - which every read
// already treats as no thresholds.
var EmptyReminderDays = json.RawMessage("[]")

// ReminderDaysJSON encodes reminder thresholds for the document_types column.
func ReminderDaysJSON(days []int) (json.RawMessage, error) {
	if len(days) == 0 {
		return EmptyReminderDays, nil
	}
	encoded, err := json.Marshal(days)
	if err != nil {
		return nil, fmt.Errorf("the reminder days cannot be stored: %w", err)
	}
	return encoded, nil
}

// Category values the document_types CHECK constraint allows.
const (
	CategoryCompliance = "compliance"
	CategoryCommercial = "commercial"
	CategoryTechnical  = "technical"
	CategoryAdmin      = "admin"
)

// Confidentiality values, shared by document types and documents.
const (
	ConfidentialityInternal   = "internal"
	ConfidentialityRestricted = "restricted"
)

// ValidCategory reports whether the value is one of the four.
func ValidCategory(category string) bool {
	switch category {
	case CategoryCompliance, CategoryCommercial, CategoryTechnical, CategoryAdmin:
		return true
	}
	return false
}

// ValidConfidentiality reports whether the value is one of the two.
func ValidConfidentiality(confidentiality string) bool {
	switch confidentiality {
	case ConfidentialityInternal, ConfidentialityRestricted:
		return true
	}
	return false
}

// ValidSequenceReset reports whether the value is one of the three reset modes.
func ValidSequenceReset(reset string) bool {
	switch reset {
	case "never", "yearly", "monthly":
		return true
	}
	return false
}

// SeedType is one row of the default catalogue. Reminder thresholds are not a
// field: the seed query derives them from RequiresExpiry, so a seeded type can
// never disagree with the array the migration writes.
type SeedType struct {
	Code                   string
	Name                   string
	Category               string
	Prefix                 string
	RequiresApproval       bool
	RequiresExpiry         bool
	DefaultConfidentiality string
	SortOrder              int32
}

// SeedTypes lists the 21 types in the order they are created. HR is the only one
// that defaults to restricted, because staff files are the reason the confidential
// flag exists (doc 9).
func SeedTypes() []SeedType {
	return []SeedType{
		{"BUS_REG", "Business registration certificate", CategoryCompliance, "REG", false, false, ConfidentialityInternal, 1},
		{"TAX_CERT", "Tax compliance certificate", CategoryCompliance, "TAX", false, true, ConfidentialityInternal, 2},
		{"NCIC_CERT", "NCIC registration certificate", CategoryCompliance, "NCI", false, true, ConfidentialityInternal, 3},
		{"TRADE_LIC", "Trading / business licence", CategoryCompliance, "LIC", false, true, ConfidentialityInternal, 4},
		{"INSURANCE", "Insurance policy", CategoryCompliance, "INS", false, true, ConfidentialityInternal, 5},
		{"GUARANTEE", "Bond / guarantee", CategoryCompliance, "GUA", true, true, ConfidentialityInternal, 6},
		{"CONTRACT", "Contract", CategoryCommercial, "CON", true, false, ConfidentialityInternal, 7},
		{"TENDER", "Tender / bid", CategoryCommercial, "TND", true, false, ConfidentialityInternal, 8},
		{"QUOTE", "Quotation", CategoryCommercial, "QUO", false, false, ConfidentialityInternal, 9},
		{"VARIATION", "Variation order", CategoryCommercial, "VAR", true, false, ConfidentialityInternal, 10},
		{"CERTIFICATE", "Payment certificate", CategoryCommercial, "IPC", true, false, ConfidentialityInternal, 11},
		{"DRAWING", "Drawing", CategoryTechnical, "DRG", false, false, ConfidentialityInternal, 12},
		{"SPEC", "Specification", CategoryTechnical, "SPC", false, false, ConfidentialityInternal, 13},
		{"METHOD", "Method statement", CategoryTechnical, "MTH", true, false, ConfidentialityInternal, 14},
		{"HSE", "Health and safety plan", CategoryTechnical, "HSE", true, false, ConfidentialityInternal, 15},
		{"REPORT", "Report", CategoryTechnical, "RPT", false, false, ConfidentialityInternal, 16},
		{"LETTER", "Letter / correspondence", CategoryAdmin, "COR", false, false, ConfidentialityInternal, 17},
		{"MINUTES", "Meeting minutes", CategoryAdmin, "MIN", false, false, ConfidentialityInternal, 18},
		{"POLICY", "Policy / procedure", CategoryAdmin, "POL", true, false, ConfidentialityInternal, 19},
		{"HR", "HR / staff document", CategoryAdmin, "HRD", false, false, ConfidentialityRestricted, 20},
		{"OTHER", "Other", CategoryAdmin, "OTH", false, false, ConfidentialityInternal, 21},
	}
}

// StarterFolderNames are the seven folders the root is born with (doc 7). The last
// one says what it is for, because a restricted folder that looks ordinary invites
// staff documents into the open one beside it.
func StarterFolderNames() []string {
	return []string{
		"Company Compliance",
		"Contracts",
		"Tenders",
		"Drawings",
		"Correspondence",
		"Policies",
		"HR (restricted)",
	}
}

// RootFolderName is the single parent every company's tree hangs from. It cannot
// be deleted, because every query that resolves a folder expects the tree to have
// one (doc 4.3).
const RootFolderName = "Documents"
