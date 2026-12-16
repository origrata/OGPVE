-- 0013_mfa.sql: MFA opt-in (nonaktif default; hanya administrator yang bisa mengaktifkan
-- untuk dirinya/user lain — lihat ADR/kebijakan di pondasi §13 & handler API).
ALTER TABLE users ADD COLUMN mfa_enabled INTEGER NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN mfa_secret_enc TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN mfa_pending_enc TEXT NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS mfa_recovery_codes (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    code_hash  TEXT NOT NULL,
    used_at    TEXT,
    created_at TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE TABLE IF NOT EXISTS mfa_challenges (
    challenge_hash TEXT PRIMARY KEY,
    user_id        INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at     TEXT NOT NULL,
    attempts       INTEGER NOT NULL DEFAULT 0,
    created_at     TEXT NOT NULL DEFAULT (datetime('now'))
);
