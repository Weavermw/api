// Package documents holds the Phase 2 rules that can be stated without a
// database: which status may follow which action, what a file is allowed to be,
// and what a new company is seeded with (doc 6.2, 7, 10, 13).
//
// The handlers do the orchestrating. Keeping the decisions here means the rules
// are unit-tested and there is exactly one place to ask why an edit was refused.
package documents

import (
	"errors"
	"fmt"
	"strings"
)

// Status is the approval state of a document (doc 6.2). The values match the
// CHECK constraint on documents.status, so a status that reaches the database is
// always one of these five.
type Status = string

const (
	StatusDraft     = "draft"
	StatusInReview  = "in_review"
	StatusApproved  = "approved"
	StatusRejected  = "rejected"
	StatusArchived  = "archived"
	StatusPending   = "pending"
	StatusCancelled = "cancelled"
)

// Action is what a person asked to do to a document's lifecycle.
type Action string

const (
	ActionSubmit  Action = "submit"
	ActionApprove Action = "approve"
	ActionReject  Action = "reject"
	ActionArchive Action = "archive"
)

var (
	ErrUnknownStatus   = errors.New("unknown document status")
	ErrUnknownAction   = errors.New("unknown document action")
	ErrInvalidFlow     = errors.New("this document cannot go through that step in its current state")
	ErrAlreadyArchived = errors.New("an archived document cannot be changed")
)

// ValidStatus reports whether the value is one of the five the column allows.
func ValidStatus(status string) bool {
	switch status {
	case StatusDraft, StatusInReview, StatusApproved, StatusRejected, StatusArchived:
		return true
	}
	return false
}

// Transition returns the status an action produces (doc 6.2). A type that does
// not require approval skips the review step entirely on submit, which is why
// requiresApproval is an argument rather than something the caller checks first.
func Transition(status string, action Action, requiresApproval bool) (string, error) {
	if !ValidStatus(status) {
		return "", ErrUnknownStatus
	}

	switch action {
	case ActionSubmit:
		if status != StatusDraft && status != StatusRejected {
			return "", fmt.Errorf("%w: only a draft or a rejected document can be submitted (it is %s)",
				ErrInvalidFlow, status)
		}
		if requiresApproval {
			return StatusInReview, nil
		}
		return StatusApproved, nil

	case ActionApprove:
		if status != StatusInReview {
			return "", fmt.Errorf("%w: only a document awaiting review can be approved (it is %s)",
				ErrInvalidFlow, status)
		}
		return StatusApproved, nil

	case ActionReject:
		if status != StatusInReview {
			return "", fmt.Errorf("%w: only a document awaiting review can be rejected (it is %s)",
				ErrInvalidFlow, status)
		}
		return StatusRejected, nil

	case ActionArchive:
		if status == StatusArchived {
			return "", ErrAlreadyArchived
		}
		if status != StatusApproved {
			return "", fmt.Errorf("%w: only an approved document can be archived (it is %s)",
				ErrInvalidFlow, status)
		}
		return StatusArchived, nil
	}

	return "", ErrUnknownAction
}

// CanEditContent reports whether the document's own details may still be edited.
// Only draft and rejected are freely editable (doc 6.2); anything further along
// has been seen by someone else, and changing it means a new version.
func CanEditContent(status string) bool {
	return status == StatusDraft || status == StatusRejected
}

// CanFile reports whether the document may still be moved, re-owned, tagged or
// shared. An archived document is a record that has been closed, so it is the one
// state where even filing decisions are frozen.
func CanFile(status string) bool {
	return ValidStatus(status) && status != StatusArchived
}

// CanAddVersion reports whether another version may be uploaded. An archived
// document is finished; a draft or rejected one is still being written, which is
// exactly what a new version is for.
func CanAddVersion(status string) bool {
	return ValidStatus(status) && status != StatusArchived
}

// AfterVersionStatus decides what a new version does to the lifecycle. Uploading
// a revision of something already approved puts it back in front of a reviewer
// (doc 6.2), while a draft stays a draft because nobody has asked for a decision
// yet.
func AfterVersionStatus(status string, requiresApproval bool) string {
	if !requiresApproval {
		return status
	}
	switch status {
	case StatusApproved, StatusInReview, StatusRejected:
		return StatusInReview
	default:
		return status
	}
}

// RequiresNewApproval reports whether the service has to open an approval
// request for the new version. It only does so when the document was already in
// the review pipeline, so a draft does not suddenly appear on somebody's to-do
// list before it is finished.
func RequiresNewApproval(status string, requiresApproval bool) bool {
	return requiresApproval && (status == StatusApproved || status == StatusInReview)
}

// CanApprove encodes the separation of duties in doc 6.2 and 13 rule 7: the
// person who sent a document for approval cannot be the one who decides, unless
// they are the company owner, who answers for the whole company anyway.
func CanApprove(status string, requestedByUserID, actorUserID uint64, isOwner bool) error {
	if status != StatusInReview {
		return fmt.Errorf("%w: only a document awaiting review can be decided (it is %s)",
			ErrInvalidFlow, status)
	}
	if !isOwner && requestedByUserID == actorUserID {
		return errors.New("you submitted this document, so somebody else has to approve it")
	}
	return nil
}

// ValidTagName checks and normalises a tag. Tags are short labels that end up in
// a unique index, so the rules are strict about length and about the difference
// between "Site A" and "site a  ".
func ValidTagName(raw string) (string, error) {
	name := strings.Join(strings.Fields(raw), " ")
	if name == "" {
		return "", errors.New("a tag needs a name")
	}
	if len(name) > 60 {
		return "", fmt.Errorf("a tag must be 60 characters or fewer, %q is %d", name, len(name))
	}
	if strings.ContainsAny(name, "/\\") {
		return "", errors.New("a tag cannot contain a slash")
	}
	return name, nil
}

// SplitTagList reads the comma-separated tag list a client sends with a create or
// an update, dropping blanks and repeats so the caller never inserts the same tag
// twice and trips the unique index.
func SplitTagList(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	seen := make(map[string]struct{})
	tags := make([]string, 0, 8)
	for _, part := range strings.Split(raw, ",") {
		name, err := ValidTagName(part)
		if err != nil {
			// A tag that is too long or empty is a typing mistake; skipping it is
			// kinder than failing the whole upload, and the response lists the tags
			// that were actually applied.
			continue
		}
		key := strings.ToLower(name)
		if _, duplicate := seen[key]; duplicate {
			continue
		}
		seen[key] = struct{}{}
		tags = append(tags, name)
	}
	return tags
}
