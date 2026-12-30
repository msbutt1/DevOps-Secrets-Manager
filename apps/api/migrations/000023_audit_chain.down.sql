-- Entries with no actor cannot satisfy the old constraint
DELETE FROM audit_logs WHERE action = 'audit.gap_accepted';
ALTER TABLE audit_logs DROP CONSTRAINT IF EXISTS audit_logs_actor_present;
ALTER TABLE audit_logs ADD CONSTRAINT audit_logs_actor_present CHECK (user_id IS NOT NULL OR service_token_id IS NOT NULL);
DROP TABLE IF EXISTS audit_chain;
DROP INDEX IF EXISTS idx_audit_logs_seq;
ALTER TABLE audit_logs DROP COLUMN IF EXISTS hash;
ALTER TABLE audit_logs DROP COLUMN IF EXISTS prev_hash;
ALTER TABLE audit_logs DROP COLUMN IF EXISTS seq;
