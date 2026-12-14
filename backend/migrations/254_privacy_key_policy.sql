CREATE TABLE IF NOT EXISTS privacy_key_policy (
    key_id BIGINT PRIMARY KEY REFERENCES api_keys(id) ON DELETE CASCADE,
    mode TEXT NOT NULL CHECK (mode IN ('standard', 'enhanced')),
    version BIGINT NOT NULL CHECK (version > 0)
);
