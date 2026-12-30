-- Two-factor login (TOTP). A row without enabled_at is a setup that has not been confirmed yet.
CREATE TABLE user_mfa (
    user_id UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    -- The shared secret, sealed with the master key of version kek_version.
    encrypted_secret BYTEA NOT NULL,
    kek_version INTEGER NOT NULL,
    enabled_at TIMESTAMPTZ,
    -- The time step of the last accepted code; only a later one is accepted, so codes work once.
    last_used_step BIGINT NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- Single-use recovery codes. Only a SHA-256 hash of each is stored.
CREATE TABLE mfa_recovery_codes (
    user_id UUID NOT NULL REFERENCES user_mfa(user_id) ON DELETE CASCADE,
    code_hash VARCHAR(64) NOT NULL,
    used_at TIMESTAMPTZ,
    PRIMARY KEY (user_id, code_hash)
);

-- A version from before two-factor login checks only the password. It can still be running during
-- a deploy, or be brought back by a rollback, so the database refuses the sessions it would start
-- or continue for these accounts. A version that checks codes says so for its own transaction.
CREATE FUNCTION require_two_factor_check() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF current_setting('vault_console.two_factor', true) IS DISTINCT FROM 'checked' THEN
        -- Turning two-factor login on holds this lock: wait for it, then look
        PERFORM 1 FROM users WHERE id = NEW.user_id FOR NO KEY UPDATE;
        IF EXISTS (SELECT 1 FROM user_mfa WHERE user_id = NEW.user_id AND enabled_at IS NOT NULL) THEN
            RAISE EXCEPTION 'this account uses two-factor login, which this version of the server does not check';
        END IF;
    END IF;
    RETURN NEW;
END
$$;
CREATE TRIGGER require_two_factor_check BEFORE INSERT ON refresh_tokens
    FOR EACH ROW EXECUTE FUNCTION require_two_factor_check();
