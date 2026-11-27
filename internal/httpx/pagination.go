package httpx

import (
	"net/http"
	"strconv"
)

// Pagination is returned by every list endpoint. Per the API convention,
// every GET that can return more than one row carries these three fields.
type Pagination struct {
	Limit  int64 `json:"limit"`
	Offset int64 `json:"offset"`
	Total  int64 `json:"total"`
}

const (
	DefaultLimit = 50
	MaxLimit     = 200
)

// ParsePagination reads ?limit= &offset= from the query string.
// Defaults are limit=50 (capped at 200) and offset=0. A non-numeric or
// out-of-range value is reported in `err` so the handler can answer 400
// instead of silently falling back.
func ParsePagination(r *http.Request) (Pagination, error) {
	return parsePagination(r.URL.Query().Get("limit"), r.URL.Query().Get("offset"))
}

func parsePagination(limitRaw, offsetRaw string) (Pagination, error) {
	p := Pagination{Limit: DefaultLimit, Offset: 0}

	if limitRaw != "" {
		limit, err := strconv.ParseInt(limitRaw, 10, 64)
		if err != nil || limit < 1 {
			return p, strconv.ErrSyntax
		}
		if limit > MaxLimit {
			limit = MaxLimit
		}
		p.Limit = limit
	}

	if offsetRaw != "" {
		offset, err := strconv.ParseInt(offsetRaw, 10, 64)
		if err != nil || offset < 0 {
			return p, strconv.ErrSyntax
		}
		p.Offset = offset
	}

	return p, nil
}

// NewPagination builds the envelope for a result set whose total is known.
func NewPagination(limit, offset, total int64) Pagination {
	return Pagination{Limit: limit, Offset: offset, Total: total}
}

// HasMore reports whether another page exists after the one just returned.
func (p Pagination) HasMore() bool {
	return p.Offset+p.Limit < p.Total
}
