package documents

import (
	"errors"
	"strings"
	"testing"
)

func TestTransitionWithoutApprovalSkipsReview(t *testing.T) {
	// A type that does not require approval goes straight to approved on submit,
	// which is what makes a drawing or a quotation usable the moment it is filed.
	got, err := Transition(StatusDraft, ActionSubmit, false)
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if got != StatusApproved {
		t.Errorf("got %q, want %q", got, StatusApproved)
	}
}

func TestTransitionTable(t *testing.T) {
	tests := []struct {
		status  string
		action  Action
		approve bool
		want    string
		wantErr error
	}{
		{StatusDraft, ActionSubmit, true, StatusInReview, nil},
		{StatusRejected, ActionSubmit, true, StatusInReview, nil},
		{StatusRejected, ActionSubmit, false, StatusApproved, nil},
		{StatusInReview, ActionSubmit, true, "", ErrInvalidFlow},
		{StatusApproved, ActionSubmit, true, "", ErrInvalidFlow},
		{StatusArchived, ActionSubmit, true, "", ErrInvalidFlow},
		{StatusInReview, ActionApprove, true, StatusApproved, nil},
		{StatusInReview, ActionReject, true, StatusRejected, nil},
		{StatusDraft, ActionApprove, true, "", ErrInvalidFlow},
		{StatusApproved, ActionApprove, true, "", ErrInvalidFlow},
		{StatusApproved, ActionArchive, true, StatusArchived, nil},
		{StatusDraft, ActionArchive, true, "", ErrInvalidFlow},
		{StatusArchived, ActionArchive, true, "", ErrAlreadyArchived},
		{nonsense, ActionSubmit, true, "", ErrUnknownStatus},
	}
	for _, tc := range tests {
		got, err := Transition(tc.status, tc.action, tc.approve)
		if tc.wantErr != nil {
			if !errors.Is(err, tc.wantErr) {
				t.Errorf("%s %s (approve=%v): got %v, want %v", tc.status, tc.action, tc.approve, err, tc.wantErr)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s %s: unexpected error %v", tc.status, tc.action, err)
			continue
		}
		if got != tc.want {
			t.Errorf("%s %s (approve=%v): got %q, want %q", tc.status, tc.action, tc.approve, got, tc.want)
		}
	}

	if _, err := Transition(StatusDraft, Action("delete"), true); !errors.Is(err, ErrUnknownAction) {
		t.Errorf("expected an unknown action to be refused, got %v", err)
	}
}

const nonsense = "half_written"

func TestEditRulesFollowDoc62(t *testing.T) {
	// Only draft and rejected are freely editable.
	for _, status := range []string{StatusDraft, StatusRejected} {
		if !CanEditContent(status) {
			t.Errorf("%s should still be editable", status)
		}
	}
	for _, status := range []string{StatusInReview, StatusApproved} {
		if CanEditContent(status) {
			t.Errorf("%s must not be editable in place; it needs a new version", status)
		}
		if !CanFile(status) {
			t.Errorf("%s can still be moved between folders", status)
		}
	}
	if CanFile(StatusArchived) || CanAddVersion(StatusArchived) || CanEditContent(StatusArchived) {
		t.Error("an archived document is closed")
	}
	if !CanAddVersion(StatusDraft) || !CanAddVersion(StatusApproved) {
		t.Error("a draft and an approved document can both take a new version")
	}
}

func TestAfterVersionStatus(t *testing.T) {
	// Doc 6.2: a new version of an approved document goes back to review when the
	// type requires approval, and stays put when it does not.
	if got := AfterVersionStatus(StatusApproved, true); got != StatusInReview {
		t.Errorf("approved + new version: got %q", got)
	}
	if got := AfterVersionStatus(StatusApproved, false); got != StatusApproved {
		t.Errorf("approved without approval required: got %q", got)
	}
	if got := AfterVersionStatus(StatusDraft, true); got != StatusDraft {
		t.Errorf("a draft stays a draft: got %q", got)
	}

	// A draft does not jump onto somebody's review list because its author added
	// a second file.
	if RequiresNewApproval(StatusDraft, true) {
		t.Error("a draft should not open an approval request on its own")
	}
	if !RequiresNewApproval(StatusApproved, true) || !RequiresNewApproval(StatusInReview, true) {
		t.Error("an approved or in-review document must have a fresh request for the new version")
	}
	if RequiresNewApproval(StatusApproved, false) {
		t.Error("a type without approval never opens a request")
	}
}

func TestCanApproveSeparatesDuties(t *testing.T) {
	const (
		alice uint64 = 11
		bob   uint64 = 22
	)

	if err := CanApprove(StatusInReview, alice, alice, false); err == nil {
		t.Error("a submitter must not be able to approve their own document")
	}
	if err := CanApprove(StatusInReview, alice, alice, true); err != nil {
		t.Errorf("the owner is the documented exception: %v", err)
	}
	if err := CanApprove(StatusInReview, alice, bob, false); err != nil {
		t.Errorf("somebody else may approve: %v", err)
	}
	if err := CanApprove(StatusDraft, alice, bob, false); !errors.Is(err, ErrInvalidFlow) {
		t.Errorf("a draft has nothing to approve, got %v", err)
	}
}

func TestCheckUploadPair(t *testing.T) {
	const docx = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"

	accepted := []struct {
		name, sniffed string
	}{
		{"contract.pdf", "application/pdf"},
		{"tender.DOCX", docx},
		{"boq.xlsx", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"},
		{"legacy.doc", "application/msword"},
		{"rates.csv", "text/plain"},
		{"note.txt", "text/plain"},
		{"photo.JPG", "image/jpeg"},
		{"drawing.dwg", "image/vnd.dwg"},
		{"drawing.dxf", "text/plain"},
		{"bundle.zip", "application/zip"},
	}
	for _, tc := range accepted {
		ext, err := CheckUploadPair(tc.name, tc.sniffed)
		if err != nil {
			t.Errorf("%q as %q should be accepted: %v", tc.name, tc.sniffed, err)
		}
		if want := NormaliseExtension(tc.name); ext != want {
			t.Errorf("%q: returned extension %q, want %q", tc.name, ext, want)
		}
	}

	rejected := []struct {
		name, sniffed, why string
	}{
		{"report.exe", "application/vnd.microsoft.portable-executable", "an executable"},
		{"notes.txt", "text/x-shellscript", "a script wearing a .txt name"},
		{"page.docx", "application/zip", "a plain zip wearing a .docx name"},
		{"page.docx", "application/vnd.microsoft.portable-executable", "an exe wearing a .docx name"},
		{"macro.xlsm", "application/vnd.ms-excel", "a macro-enabled workbook is not on the list"},
		{"archive.tar", "application/x-tar", "tar is not on the list"},
		{"README", "", "no extension at all"},
		{"index.php", "application/x-php", "a php script whose extension is not allowed"},
		{"data.json", "application/json", "json is not an allowed document type"},
	}
	for _, tc := range rejected {
		if _, err := CheckUploadPair(tc.name, tc.sniffed); err == nil {
			t.Errorf("%q as %q should have been refused (%s)", tc.name, tc.sniffed, tc.why)
		}
	}
}

func TestSanitiseFileName(t *testing.T) {
	tests := []struct {
		raw, want string
	}{
		{`C:\Users\Bob\Downloads\Tender Doc.PDF`, "Tender Doc.PDF"},
		{"/var/tmp/invoice final.pdf", "invoice final.pdf"},
		{"two  spaces.pdf", "two spaces.pdf"},
		{".hidden.pdf", "hidden.pdf"},
		{"evil\x00name.pdf", "evilname.pdf"},
		{"quote<1>.docx", "quote_1_.docx"},
		{"  trailing  .txt", "trailing .txt"},
	}
	for _, tc := range tests {
		got, err := SanitiseFileName(tc.raw)
		if err != nil {
			t.Errorf("%q: %v", tc.raw, err)
			continue
		}
		if got != tc.want {
			t.Errorf("%q: got %q, want %q", tc.raw, got, tc.want)
		}
	}

	for _, unusable := range []string{"", "   ", "..", "/", "\\", "..."} {
		if _, err := SanitiseFileName(unusable); !errors.Is(err, ErrFileNameUnusable) {
			t.Errorf("%q should have been unusable, got %v", unusable, err)
		}
	}

	// The result has to be safe inside a quoted Content-Disposition header and
	// short enough for files.original_name.
	long := strings.Repeat("a", 300) + ".pdf"
	got, err := SanitiseFileName(long)
	if err != nil {
		t.Fatalf("long name: %v", err)
	}
	if len(got) > 255 {
		t.Errorf("sanitised name is %d bytes, over the 255 byte column", len(got))
	}
	if !strings.HasSuffix(got, ".pdf") {
		t.Errorf("the extension must survive truncation, got %q", got)
	}
}

func TestCheckSizeAndQuota(t *testing.T) {
	const limit = 50 << 20
	if err := CheckSize(0, limit); err == nil {
		t.Error("an empty upload should be refused")
	}
	if err := CheckSize(-1, limit); err == nil {
		t.Error("a negative size is not a file")
	}
	if err := CheckSize(limit, limit); err != nil {
		t.Errorf("exactly the limit should pass: %v", err)
	}
	if err := CheckSize(limit+1, limit); err == nil {
		t.Error("one byte over the limit should be refused")
	}

	if err := CheckQuota(0, 1<<20, 0); err != nil {
		t.Errorf("a plan with no cap should never block: %v", err)
	}
	if err := CheckQuota(90<<20, 20<<20, 100); err == nil {
		t.Error("going over the plan's storage should be refused")
	}
	if err := CheckQuota(80<<20, 20<<20, 100); err != nil {
		t.Errorf("exactly filling the plan should pass: %v", err)
	}
}

func TestMaxUploadBytesNeverExceedsTheHardCeiling(t *testing.T) {
	if got := MaxUploadBytes(0); got != DefaultMaxUploadBytes {
		t.Errorf("an unset plan limit should fall back to the default, got %d", got)
	}
	if got := MaxUploadBytes(100000); got != HardMaxUploadBytes {
		t.Errorf("a generous plan should still hit the server ceiling, got %d", got)
	}
	if got := MaxUploadBytes(10); got != 10<<20 {
		t.Errorf("a small plan limit should be respected, got %d", got)
	}
}

func TestTagNameRules(t *testing.T) {
	name, err := ValidTagName("  Site   A ")
	if err != nil {
		t.Fatalf("tag name: %v", err)
	}
	if name != "Site A" {
		t.Errorf("got %q, want %q", name, "Site A")
	}
	if _, err := ValidTagName("   "); err == nil {
		t.Error("a tag needs a name")
	}
	if _, err := ValidTagName(strings.Repeat("x", 61)); err == nil {
		t.Error("a tag longer than the column should be refused")
	}
	if _, err := ValidTagName("a/b"); err == nil {
		t.Error("a slash would be confusing in a label")
	}

	tags := SplitTagList("Tender, , tender ,Phase 2,,")
	if len(tags) != 2 {
		t.Fatalf("expected two tags, got %v", tags)
	}
	if tags[0] != "Tender" || tags[1] != "Phase 2" {
		t.Errorf("unexpected tags %v", tags)
	}
	if got := SplitTagList("   "); got != nil {
		t.Errorf("an empty list should be nothing at all, got %v", got)
	}
}

func TestSeedCatalogueMatchesTheMigration(t *testing.T) {
	seed := SeedTypes()
	if len(seed) != 21 {
		t.Fatalf("doc 7 lists 21 types, got %d", len(seed))
	}

	seenCode := make(map[string]struct{})
	seenPrefix := make(map[string]struct{})
	expiry := 0
	approval := 0
	for i, s := range seed {
		if _, taken := seenCode[s.Code]; taken {
			t.Errorf("duplicate type code %q", s.Code)
		}
		seenCode[s.Code] = struct{}{}
		if _, taken := seenPrefix[s.Prefix]; taken {
			t.Errorf("two types share the prefix %q, so they would generate the same number", s.Prefix)
		}
		seenPrefix[s.Prefix] = struct{}{}

		if !ValidCategory(s.Category) {
			t.Errorf("%s: category %q is not one the column allows", s.Code, s.Category)
		}
		if !ValidConfidentiality(s.DefaultConfidentiality) {
			t.Errorf("%s: confidentiality %q is not valid", s.Code, s.DefaultConfidentiality)
		}
		if s.SortOrder != int32(i+1) {
			t.Errorf("%s: sort_order %d should follow the list position %d", s.Code, s.SortOrder, i+1)
		}
		if len(s.Code) > 40 || len(s.Name) > 120 || len(s.Prefix) > 6 {
			t.Errorf("%s: one field is longer than its column", s.Code)
		}
		if s.RequiresExpiry {
			// The thresholds themselves are no longer a field: the seed query derives
			// them from requires_expiry, so a seeded type cannot disagree with the array
			// the backfill migration writes. What is worth checking here is that the
			// catalogue and the defaults the settings screen offers are the same list.
			expiry++
			if got, err := ReminderDaysJSON(DefaultReminderDays); err != nil || string(got) != "[90,60,30,7]" {
				t.Errorf("%s: the default thresholds should encode as [90,60,30,7], got %s (%v)", s.Code, got, err)
			}
		}
		if !s.RequiresExpiry {
			if got, err := ReminderDaysJSON(nil); err != nil || string(got) != "[]" {
				t.Errorf("a type without expiry should store an empty array, got %s (%v)", got, err)
			}
		}
		if s.RequiresApproval {
			approval++
		}
	}

	// These two counts are the same ones verified against the live database, so a
	// drift here means the Go seed list and the migration no longer agree.
	if expiry != 5 {
		t.Errorf("doc 7 marks five types as expiring, got %d", expiry)
	}
	if approval != 8 {
		t.Errorf("doc 7 marks eight types as needing approval, got %d", approval)
	}

	hr, found := func() (SeedType, bool) {
		for _, s := range seed {
			if s.Code == "HR" {
				return s, true
			}
		}
		return SeedType{}, false
	}()
	if !found || hr.DefaultConfidentiality != ConfidentialityRestricted {
		t.Error("HR documents must default to restricted (doc 9)")
	}
	for _, s := range seed {
		if s.Code != "HR" && s.DefaultConfidentiality != ConfidentialityInternal {
			t.Errorf("%s should default to internal", s.Code)
		}
	}

	if len(StarterFolderNames()) != 7 {
		t.Errorf("doc 7 seeds seven starter folders")
	}
}

func TestValidValueChecks(t *testing.T) {
	for _, category := range []string{CategoryCompliance, CategoryCommercial, CategoryTechnical, CategoryAdmin} {
		if !ValidCategory(category) {
			t.Errorf("%q should be a valid category", category)
		}
	}
	if ValidCategory("finance") {
		t.Error("a category outside the CHECK constraint must be refused")
	}
	if ValidStatus("expired") {
		t.Error("expired is computed from the date, never stored (doc 4.5)")
	}
	for _, reset := range []string{"never", "yearly", "monthly"} {
		if !ValidSequenceReset(reset) {
			t.Errorf("%q should be a valid reset", reset)
		}
	}
	if ValidSequenceReset("daily") {
		t.Error("daily resets are not a thing in this phase")
	}
}
