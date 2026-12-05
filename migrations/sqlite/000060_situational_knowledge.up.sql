CREATE TABLE IF NOT EXISTS situational_knowledge_sessions (
    id                     VARCHAR(36) PRIMARY KEY,
    tenant_id              INTEGER     NOT NULL,
    knowledge_id           VARCHAR(36) NOT NULL,
    knowledge_base_id      VARCHAR(36) NOT NULL,
    status                 VARCHAR(16) NOT NULL DEFAULT 'active',
    turn_count             INTEGER     NOT NULL DEFAULT 0,
    max_turns              INTEGER     NOT NULL DEFAULT 5,
    messages               TEXT        NOT NULL DEFAULT '[]',
    generated_knowledge_id VARCHAR(36),
    created_by             INTEGER,
    error_message          TEXT,
    created_at             DATETIME    NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at             DATETIME    NOT NULL DEFAULT CURRENT_TIMESTAMP,
    deleted_at             DATETIME
);
CREATE INDEX IF NOT EXISTS idx_sks_knowledge ON situational_knowledge_sessions(knowledge_id);
CREATE INDEX IF NOT EXISTS idx_sks_tenant    ON situational_knowledge_sessions(tenant_id);
CREATE INDEX IF NOT EXISTS idx_sks_kb_status ON situational_knowledge_sessions(knowledge_base_id, status);
