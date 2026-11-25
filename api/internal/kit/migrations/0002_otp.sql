-- One-time codes by SMS (track K2, docs/plans/kit.md): the code an app last
-- sent to a phone, kept as its HMAC under the kit's key secret, never the code.
-- A row an app and phone: a new send replaces it, and a code used up, or out
-- of tries, is deleted. Idempotent, so it may be applied again.
CREATE TABLE IF NOT EXISTS kit_otp_codes (
    app        text        NOT NULL,
    phone      text        NOT NULL,
    code_hash  bytea       NOT NULL,
    expires_at timestamptz NOT NULL,
    attempts   integer     NOT NULL DEFAULT 0,
    sent_at    timestamptz NOT NULL,
    PRIMARY KEY (app, phone)
);

-- A send sweeps the codes that have stopped working.
CREATE INDEX IF NOT EXISTS kit_otp_codes_expires_at ON kit_otp_codes (expires_at);
