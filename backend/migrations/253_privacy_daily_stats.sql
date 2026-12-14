CREATE TABLE IF NOT EXISTS privacy_daily_stats (
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    day DATE NOT NULL,
    protocol TEXT NOT NULL CHECK (protocol IN ('chat','responses','messages')),
    checked BIGINT NOT NULL,
    masked BIGINT NOT NULL,
    blocked BIGINT NOT NULL,
    items BIGINT NOT NULL,
    elapsed_us BIGINT NOT NULL,
    PRIMARY KEY (user_id, day, protocol)
);
CREATE INDEX IF NOT EXISTS privacy_daily_stats_day_idx ON privacy_daily_stats(day);
