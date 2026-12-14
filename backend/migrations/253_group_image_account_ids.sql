-- NULL and [] preserve existing scheduling for groups without dedicated image accounts.
ALTER TABLE groups ADD COLUMN IF NOT EXISTS image_account_ids JSONB;
