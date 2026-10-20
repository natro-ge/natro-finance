-- Own Android app (PLAN.md section 10.1, Phase 4). The devices table came
-- with the first migration; this adds pairing, signed-request nonces and
-- which capturer sent each message.

-- One-time codes the dashboard shows as a QR code. Only a SHA-256 of the
-- code is stored; device_id is set once a phone used it.
CREATE TABLE pairing_codes (
    code_hash  TEXT PRIMARY KEY,
    created_at TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    device_id  INTEGER REFERENCES devices (id)
);

-- Nonces of signed requests, kept until their timestamp would be refused
-- anyway, so a captured request can't be sent again.
CREATE TABLE device_nonces (
    nonce      TEXT PRIMARY KEY,
    device_id  INTEGER NOT NULL REFERENCES devices (id),
    expires_at TEXT NOT NULL
) WITHOUT ROWID;
CREATE INDEX device_nonces_expires ON device_nonces (expires_at);

-- The phone that sent a message; NULL is the shared token (MacroDroid).
ALTER TABLE raw_events ADD COLUMN device_id INTEGER REFERENCES devices (id);
-- Set on a message another capturer had already sent (the app and MacroDroid
-- side by side). Such a copy is stored as ignored and never parsed.
ALTER TABLE raw_events ADD COLUMN duplicate_of INTEGER REFERENCES raw_events (id);
CREATE INDEX raw_events_duplicate_of ON raw_events (duplicate_of);
