-- +goose Up
ALTER TABLE posting_events MODIFY status VARCHAR(20) NOT NULL DEFAULT 'pending';
ALTER TABLE posting_events DROP CHECK chk_pe_status;
ALTER TABLE posting_events
    ADD CONSTRAINT chk_pe_status
    CHECK (status IN ('pending', 'journal_created', 'posted', 'failed', 'skipped'));

-- +goose Down
UPDATE posting_events
SET status = 'failed', error = COALESCE(error, 'draft journal exists; posting status migration was rolled back')
WHERE status = 'journal_created';
ALTER TABLE posting_events DROP CHECK chk_pe_status;
ALTER TABLE posting_events MODIFY status VARCHAR(10) NOT NULL DEFAULT 'pending';
ALTER TABLE posting_events
    ADD CONSTRAINT chk_pe_status
    CHECK (status IN ('pending', 'posted', 'failed', 'skipped'));
