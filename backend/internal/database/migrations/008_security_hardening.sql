-- 008_security_hardening.sql: Track last accepted TOTP time-step to prevent RFC 6238 replay within 90s window
ALTER TABLE users ADD COLUMN totp_last_step INTEGER NOT NULL DEFAULT 0;
