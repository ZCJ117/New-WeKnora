DROP INDEX IF EXISTS idx_knowledges_uploader_id;
ALTER TABLE knowledges DROP COLUMN IF EXISTS uploader_id;
