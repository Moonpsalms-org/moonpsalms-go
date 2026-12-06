BEGIN;

CREATE TABLE IF NOT EXISTS units (
    unit_key UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    source_key TEXT UNIQUE NOT NULL,
    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    last_seen_snapshot TEXT NOT NULL,
    input_hash TEXT NOT NULL,
    naming_rule_id TEXT NOT NULL,
    resource_role TEXT NOT NULL,
    title_primary TEXT NOT NULL,
    parsed JSONB NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS units_active_role_idx ON units (is_active, resource_role);
CREATE INDEX IF NOT EXISTS units_naming_rule_idx ON units (naming_rule_id);

CREATE TABLE IF NOT EXISTS api_cache (
    cache_id BIGSERIAL PRIMARY KEY,
    source TEXT NOT NULL CHECK (source IN ('nextmoe', 'vndb', 'bangumi')),
    kind TEXT NOT NULL CHECK (kind IN ('search', 'batch_refs', 'detail')),
    request_key TEXT NOT NULL,
    http_status INT NOT NULL,
    result_status TEXT NOT NULL CHECK (result_status IN
        ('ok', 'empty', 'not_found', 'auth_error', 'rate_limited', 'error')),
    response_hash TEXT NOT NULL,
    request JSONB NOT NULL,
    response JSONB NOT NULL,
    meta JSONB NOT NULL DEFAULT '{}'::jsonb,
    fetched_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (source, kind, request_key)
);

CREATE TABLE IF NOT EXISTS work_registry (
    work_key UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    primary_ref TEXT UNIQUE,
    selected_refs JSONB NOT NULL DEFAULT '[]'::jsonb,
    selected_evidence JSONB NOT NULL DEFAULT '{}'::jsonb,
    overrides JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS reviews (
    unit_key UUID PRIMARY KEY REFERENCES units(unit_key),
    work_key UUID REFERENCES work_registry(work_key),
    release_key TEXT,
    resolved_role TEXT,
    extra_targets JSONB,
    match_confidence TEXT CHECK (match_confidence IN ('high', 'medium', 'low', 'unmatched')),
    review_status TEXT NOT NULL CHECK (review_status IN
        ('pending', 'auto_approved', 'pending_llm', 'llm_suggested', 'pending_human',
         'approved', 'rejected', 'hold', 'stale')),
    decision_source TEXT CHECK (decision_source IN ('rule', 'llm', 'human')),
    candidates JSONB NOT NULL DEFAULT '[]'::jsonb,
    review_basis JSONB NOT NULL DEFAULT '{}'::jsonb,
    review_note TEXT,
    reviewed_at TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS reviews_status_idx ON reviews (review_status);
CREATE INDEX IF NOT EXISTS reviews_work_idx ON reviews (work_key);
CREATE INDEX IF NOT EXISTS reviews_confidence_idx ON reviews (match_confidence);

CREATE OR REPLACE VIEW v_review_queue AS
SELECT u.unit_key, u.source_key, u.is_active, u.naming_rule_id, u.resource_role,
       u.title_primary, r.match_confidence, r.review_status, r.decision_source,
       r.work_key, r.resolved_role, r.review_note
FROM units u LEFT JOIN reviews r USING (unit_key);

CREATE OR REPLACE VIEW v_work_summary AS
SELECT w.work_key, w.primary_ref, COUNT(r.unit_key) AS unit_count,
       COUNT(r.unit_key) FILTER (WHERE r.review_status IN ('approved', 'auto_approved'))
           AS approved_unit_count,
       w.selected_refs, w.overrides, w.updated_at
FROM work_registry w LEFT JOIN reviews r USING (work_key)
GROUP BY w.work_key;

COMMIT;
