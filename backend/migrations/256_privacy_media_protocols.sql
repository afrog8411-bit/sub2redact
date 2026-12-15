ALTER TABLE privacy_daily_stats
    DROP CONSTRAINT privacy_daily_stats_protocol_check,
    ADD CONSTRAINT privacy_daily_stats_protocol_check
        CHECK (protocol IN ('chat','responses','messages','images','gemini'));
