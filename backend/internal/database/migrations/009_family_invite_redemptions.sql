CREATE TABLE family_invite_redemptions (
    invite_id TEXT NOT NULL REFERENCES family_invites(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL,
    username TEXT NOT NULL,
    registered_at TEXT NOT NULL,
    PRIMARY KEY (invite_id, user_id)
);

-- Existing registrations can be attributed only when a matching audit entry survives.
INSERT OR IGNORE INTO family_invite_redemptions (invite_id, user_id, username, registered_at)
SELECT i.id, a.target_id,
       COALESCE(u.username, CASE WHEN json_valid(a.metadata_json) THEN json_extract(a.metadata_json, '$.username') END, ''),
       COALESCE(u.created_at, a.created_at)
FROM audit_logs a
JOIN family_invites i
    ON i.code = CASE WHEN json_valid(a.metadata_json)
                     THEN trim(json_extract(a.metadata_json, '$.inviteCode')) END
LEFT JOIN users u ON u.id = a.target_id
WHERE a.action = 'AUTH_INVITE_REGISTER' AND a.target_type = 'USER'
  AND a.target_id <> '' AND a.created_at >= i.created_at
ORDER BY a.id;
