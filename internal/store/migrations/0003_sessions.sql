-- Dashboard login sessions (PLAN.md section 9). Only a SHA-256 of the cookie
-- value is stored, so a database copy can't be used to log in.
CREATE TABLE sessions (
    token_hash TEXT PRIMARY KEY,
    created_at TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    last_seen  TEXT NOT NULL,
    ip         TEXT NOT NULL DEFAULT '',
    user_agent TEXT NOT NULL DEFAULT ''
);

CREATE INDEX sessions_expires ON sessions (expires_at);
