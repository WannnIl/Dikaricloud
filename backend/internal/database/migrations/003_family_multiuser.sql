-- 003_family_multiuser.sql: Family Storage Pool, Internal User Shares & Invite Tokens

CREATE TABLE IF NOT EXISTS user_shares (
    id TEXT PRIMARY KEY,
    node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    owner_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    recipient_id TEXT REFERENCES users(id) ON DELETE CASCADE,
    is_family_wide INTEGER NOT NULL DEFAULT 0,
    permission TEXT NOT NULL CHECK (permission IN ('VIEWER', 'EDITOR')) DEFAULT 'VIEWER',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_user_shares_node ON user_shares(node_id);
CREATE INDEX IF NOT EXISTS idx_user_shares_owner ON user_shares(owner_id);
CREATE INDEX IF NOT EXISTS idx_user_shares_recipient ON user_shares(recipient_id, is_family_wide);

CREATE TABLE IF NOT EXISTS family_invites (
    id TEXT PRIMARY KEY,
    code TEXT NOT NULL UNIQUE COLLATE NOCASE,
    creator_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    quota_bytes INTEGER NOT NULL DEFAULT 0,
    max_uses INTEGER NOT NULL DEFAULT 1,
    used_count INTEGER NOT NULL DEFAULT 0,
    expires_at TEXT NOT NULL,
    is_active INTEGER NOT NULL DEFAULT 1,
    note TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_family_invites_code ON family_invites(code);
