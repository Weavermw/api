-- +goose Up
-- The Taxation (Amendment) Act No. 36 of 2025 took effect on 31 December 2025,
-- so PAYE for pay dates from that day onward must resolve to the 2026 schedule.
-- The seed recorded 1 Jan 2026, which left 31 Dec 2025 runs without a table.
UPDATE tax_tables
SET effective_from = '2025-12-31',
    source_note = 'Taxation (Amendment) Act No. 36 of 2025, effective 31 Dec 2025'
WHERE code = 'MW-PAYE-2026-01';

-- +goose Down
UPDATE tax_tables
SET effective_from = '2026-01-01',
    source_note = 'Taxation (Amendment) Act 2025, effective 1 Jan 2026'
WHERE code = 'MW-PAYE-2026-01';
