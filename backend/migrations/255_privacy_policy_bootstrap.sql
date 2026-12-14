-- One row per database, including installations that first start without a model.
CREATE TABLE IF NOT EXISTS privacy_policy_bootstrap (
    singleton BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (singleton),
    legacy_enhanced BOOLEAN NOT NULL,
    completed_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
