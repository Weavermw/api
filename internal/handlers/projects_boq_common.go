package handlers

import (
	"database/sql"
	"fmt"
	"strconv"
	"strings"

	"github.com/konzani/buildflow/internal/db"
)

// Shared Phase 4B plumbing: snapshot keys, insert ids and user-facing errors
// raised inside a transaction that the endpoint turns into a 400.

// newKeyBytes mints a BINARY(16) section/item/resource key. Keys ride along
// when a revision is cloned, which is what lets the comparison and the budget
// sync see the same line across snapshots.
func newKeyBytes() []byte {
	b, _ := db.NewPublicID()
	return b
}

func insertID(res sql.Result) (uint64, error) {
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	return uint64(id), nil
}

type boqUserError struct{ msg string }

func (e *boqUserError) Error() string { return e.msg }

func errf(format string, args ...any) error {
	return &boqUserError{msg: fmt.Sprintf(format, args...)}
}

func firstString(vals ...*string) string {
	for _, v := range vals {
		if v != nil && strings.TrimSpace(*v) != "" {
			return strings.TrimSpace(*v)
		}
	}
	return ""
}

func stringValue(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

// numStr and toInt64 unwrap the interface{} values sqlc hands back for
// COALESCE'd aggregates, which MySQL drivers may deliver as bytes, strings or
// int64 depending on the expression.
func numStr(v any) string {
	switch t := v.(type) {
	case nil:
		return "0"
	case string:
		return t
	case []byte:
		return string(t)
	case int64:
		return strconv.FormatInt(t, 10)
	default:
		return fmt.Sprint(t)
	}
}

func toInt64(v any) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(numStr(v)), 10, 64)
	if err != nil {
		return 0
	}
	return n
}
