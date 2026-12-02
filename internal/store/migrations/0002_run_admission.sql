ALTER TABLE runs ADD COLUMN policy_version INTEGER CHECK(policy_version > 0);
ALTER TABLE runs ADD COLUMN draft_request_json TEXT CHECK(draft_request_json IS NULL OR json_valid(draft_request_json));
ALTER TABLE runs ADD COLUMN quota_pool_id TEXT REFERENCES quota_pools(id);
ALTER TABLE runs ADD COLUMN quota_estimate REAL CHECK(quota_estimate >= 0);
CREATE INDEX runs_quota_reservations ON runs(quota_pool_id, state);
CREATE INDEX usage_by_pool ON usage_records(pool_id, id);
