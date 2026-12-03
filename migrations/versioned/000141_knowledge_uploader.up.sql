ALTER TABLE knowledges ADD COLUMN IF NOT EXISTS uploader_id VARCHAR(36) NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_knowledges_uploader_id ON knowledges(uploader_id);
