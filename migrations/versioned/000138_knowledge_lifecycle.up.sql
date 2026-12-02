ALTER TABLE knowledges ADD COLUMN lifecycle_status VARCHAR(16) NOT NULL DEFAULT 'active';
ALTER TABLE knowledges ADD COLUMN valid_from TIMESTAMPTZ;
ALTER TABLE knowledges ADD COLUMN valid_to TIMESTAMPTZ;
ALTER TABLE knowledges ADD COLUMN superseded_by VARCHAR(36) NOT NULL DEFAULT '';
ALTER TABLE knowledges ADD COLUMN lifecycle_note VARCHAR(500) NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_knowledges_lifecycle_status ON knowledges(lifecycle_status);
CREATE INDEX IF NOT EXISTS idx_knowledges_superseded_by ON knowledges(superseded_by);
