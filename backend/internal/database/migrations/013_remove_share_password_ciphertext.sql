-- Scrub the old reversible values before removing the column.
PRAGMA secure_delete = ON;
UPDATE shares SET password_ciphertext = NULL WHERE password_ciphertext IS NOT NULL;
ALTER TABLE shares DROP COLUMN password_ciphertext;
PRAGMA secure_delete = OFF;
