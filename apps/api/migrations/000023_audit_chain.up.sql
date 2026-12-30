-- Tamper evidence for the audit log. Every new entry gets a gapless number, the hash of the entry
-- before it and an HMAC of its own columns (see internal/audit/chain.go). Entries written before
-- this migration keep NULL in all three and are sealed together by the chain's genesis record,
-- which the API creates because only it holds the key.
ALTER TABLE audit_logs ADD COLUMN seq BIGINT;
ALTER TABLE audit_logs ADD COLUMN prev_hash BYTEA;
ALTER TABLE audit_logs ADD COLUMN hash BYTEA;
CREATE UNIQUE INDEX idx_audit_logs_seq ON audit_logs(seq);

-- "keys accept-audit-gap" is run by whoever operates the server, who is not a user
ALTER TABLE audit_logs DROP CONSTRAINT audit_logs_actor_present;
ALTER TABLE audit_logs ADD CONSTRAINT audit_logs_actor_present
    CHECK (user_id IS NOT NULL OR service_token_id IS NOT NULL OR action = 'audit.gap_accepted');

-- One row: the chain's key (wrapped by the master key), what it sealed when it began, and the
-- newest entry, so that removing entries from the end is noticed.
CREATE TABLE audit_chain (
    id BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (id),
    wrapped_key BYTEA NOT NULL,
    kek_version INTEGER NOT NULL CHECK (kek_version > 0),
    created_at TIMESTAMPTZ NOT NULL,
    pre_count BIGINT NOT NULL,
    pre_digest BYTEA NOT NULL,
    genesis_mac BYTEA NOT NULL,
    head_seq BIGINT NOT NULL,
    head_hash BYTEA NOT NULL,
    head_mac BYTEA NOT NULL
);
