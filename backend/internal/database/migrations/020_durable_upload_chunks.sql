-- Older servers acknowledged chunks before their bytes were durable. The
-- staged bytes cannot be verified without the original file. Existing clients
-- restart a missing session and the staging cleanup trigger removes its file.
DELETE FROM upload_sessions WHERE ltrim(uploaded_bitmap, '0') <> '';
