-- Phase 3 document and record numbering (doc 5.7, 12).
--
-- number_sequences is the gap-free counter behind employee numbers, contract
-- numbers and payroll run numbers. The three statements below are the whole
-- protocol, and they only work inside a transaction: Ensure reserves the row,
-- Bump takes the row lock, Read sees the value this transaction just wrote. Two
-- people creating an employee in the same second therefore get 0021 and 0022
-- rather than both being told they were first - the same approach Phase 2 uses
-- for document numbers, kept separate because a series here belongs to the
-- company's HR rules rather than to a document type.

-- name: EnsureNumberSequenceRow :exec
INSERT IGNORE INTO number_sequences (company_id, series_code, period_key, current_value)
VALUES (?, ?, ?, 0);

-- name: BumpNumberSequence :exec
UPDATE number_sequences SET current_value = current_value + 1
WHERE company_id = sqlc.arg('company_id')
  AND series_code = sqlc.arg('series_code')
  AND period_key = sqlc.arg('period_key');

-- name: ReadNumberSequence :one
SELECT current_value FROM number_sequences
WHERE company_id = sqlc.arg('company_id')
  AND series_code = sqlc.arg('series_code')
  AND period_key = sqlc.arg('period_key');

-- Peek is the read-only sibling used by a settings preview: it reports the number
-- the next record would get without reserving it, so showing a company what
-- "EMP-{SEQ:4}" means cannot burn a number.
-- name: PeekNumberSequence :one
SELECT CAST(COALESCE(MAX(current_value), 0) AS UNSIGNED) AS current_value
FROM number_sequences
WHERE company_id = sqlc.arg('company_id')
  AND series_code = sqlc.arg('series_code')
  AND period_key = sqlc.arg('period_key');
