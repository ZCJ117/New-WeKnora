DROP INDEX IF EXISTS idx_knowledges_superseded_by;
DROP INDEX IF EXISTS idx_knowledges_lifecycle_status;
ALTER TABLE knowledges DROP COLUMN lifecycle_note;
ALTER TABLE knowledges DROP COLUMN superseded_by;
ALTER TABLE knowledges DROP COLUMN valid_to;
ALTER TABLE knowledges DROP COLUMN valid_from;
ALTER TABLE knowledges DROP COLUMN lifecycle_status;
