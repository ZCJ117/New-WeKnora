DROP INDEX IF EXISTS idx_sessions_project_id;
ALTER TABLE sessions DROP COLUMN IF EXISTS project_id;
DROP INDEX IF EXISTS idx_knowledge_bases_project_id;
ALTER TABLE knowledge_bases DROP COLUMN IF EXISTS project_id;
DROP TABLE IF EXISTS projects;
