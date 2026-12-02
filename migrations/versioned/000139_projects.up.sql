CREATE TABLE IF NOT EXISTS projects (
    id          VARCHAR(36) PRIMARY KEY,
    tenant_id   BIGINT NOT NULL,
    name        VARCHAR(255) NOT NULL,
    description TEXT,
    color       VARCHAR(32),
    created_by  VARCHAR(36),
    created_at  TIMESTAMPTZ,
    updated_at  TIMESTAMPTZ,
    deleted_at  TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_projects_tenant_id ON projects(tenant_id);
CREATE INDEX IF NOT EXISTS idx_projects_deleted_at ON projects(deleted_at);
CREATE UNIQUE INDEX IF NOT EXISTS ux_projects_tenant_name
    ON projects(tenant_id, name) WHERE deleted_at IS NULL;

ALTER TABLE knowledge_bases ADD COLUMN IF NOT EXISTS project_id VARCHAR(36) DEFAULT NULL;
CREATE INDEX IF NOT EXISTS idx_knowledge_bases_project_id ON knowledge_bases(project_id);

ALTER TABLE sessions ADD COLUMN IF NOT EXISTS project_id VARCHAR(36) DEFAULT NULL;
CREATE INDEX IF NOT EXISTS idx_sessions_project_id ON sessions(project_id);
