DROP INDEX IF EXISTS idx_knowledges_superseded_by;
DROP INDEX IF EXISTS idx_knowledges_lifecycle_status;
ALTER TABLE knowledges DROP COLUMN IF EXISTS lifecycle_note;
ALTER TABLE knowledges DROP COLUMN IF EXISTS superseded_by;
ALTER TABLE knowledges DROP COLUMN IF EXISTS valid_to;
ALTER TABLE knowledges DROP COLUMN IF EXISTS valid_from;
ALTER TABLE knowledges DROP COLUMN IF EXISTS lifecycle_status;
