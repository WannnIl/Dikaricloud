-- Ordinary and pre-existing sessions reserve their entire logical size.
ALTER TABLE upload_sessions ADD COLUMN replacement_credit INTEGER NOT NULL DEFAULT 0 CHECK (replacement_credit BETWEEN 0 AND total_size);
ALTER TABLE upload_sessions ADD COLUMN replacement_guard TEXT NOT NULL DEFAULT '';
