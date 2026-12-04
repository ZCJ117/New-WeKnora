ALTER TABLE knowledge_bases DROP COLUMN IF EXISTS quality_config;
DROP INDEX IF EXISTS idx_knowledges_quality_status;
ALTER TABLE knowledges DROP COLUMN IF EXISTS quality_checked_at;
ALTER TABLE knowledges DROP COLUMN IF EXISTS quality_status;
DROP INDEX IF EXISTS idx_quality_reports_tenant;
DROP INDEX IF EXISTS idx_quality_reports_status;
DROP INDEX IF EXISTS idx_quality_reports_kb;
DROP INDEX IF EXISTS uq_quality_reports_knowledge;
DROP TABLE IF EXISTS knowledge_quality_reports;
