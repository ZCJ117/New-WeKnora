CREATE TABLE IF NOT EXISTS knowledge_quality_reports (
    id                VARCHAR(36) PRIMARY KEY,
    tenant_id         BIGINT      NOT NULL,
    knowledge_id      VARCHAR(36) NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL,
    status            VARCHAR(16) NOT NULL DEFAULT 'unknown',
    score             INTEGER     NOT NULL DEFAULT 0,
    doc_type          VARCHAR(32) NOT NULL DEFAULT '',
    doc_type_source   VARCHAR(16) NOT NULL DEFAULT '',
    error_count       INTEGER     NOT NULL DEFAULT 0,
    warning_count     INTEGER     NOT NULL DEFAULT 0,
    issues            JSONB       NOT NULL DEFAULT '[]',
    snapshot          JSONB       NOT NULL DEFAULT '{}',
    snapshot_version  INTEGER     NOT NULL DEFAULT 1,
    ruleset_version   INTEGER     NOT NULL DEFAULT 1,
    checked_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at        TIMESTAMPTZ
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_quality_reports_knowledge ON knowledge_quality_reports(knowledge_id);
CREATE INDEX IF NOT EXISTS idx_quality_reports_kb      ON knowledge_quality_reports(knowledge_base_id);
CREATE INDEX IF NOT EXISTS idx_quality_reports_status  ON knowledge_quality_reports(knowledge_base_id, status);
CREATE INDEX IF NOT EXISTS idx_quality_reports_tenant  ON knowledge_quality_reports(tenant_id);

ALTER TABLE knowledges ADD COLUMN quality_status     VARCHAR(16) NOT NULL DEFAULT '';
ALTER TABLE knowledges ADD COLUMN quality_checked_at TIMESTAMPTZ;
CREATE INDEX IF NOT EXISTS idx_knowledges_quality_status ON knowledges(quality_status);

ALTER TABLE knowledge_bases ADD COLUMN quality_config JSONB;
