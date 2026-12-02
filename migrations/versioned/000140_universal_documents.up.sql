CREATE TABLE IF NOT EXISTS universal_doc_batches (
    id           VARCHAR(36) PRIMARY KEY,
    tenant_id    BIGINT NOT NULL,
    batch_kind   VARCHAR(16) NOT NULL,
    display_name VARCHAR(512) NOT NULL,
    folder_path  VARCHAR(1024) NOT NULL DEFAULT '',
    creator_id   VARCHAR(36),
    created_at   TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_universal_doc_batches_tenant_id ON universal_doc_batches(tenant_id);
CREATE INDEX IF NOT EXISTS idx_universal_doc_batches_creator_id ON universal_doc_batches(creator_id);

CREATE TABLE IF NOT EXISTS universal_doc_batch_items (
    batch_id     VARCHAR(36) NOT NULL,
    knowledge_id VARCHAR(36) NOT NULL,
    tenant_id    BIGINT NOT NULL,
    PRIMARY KEY (batch_id, knowledge_id)
);
CREATE INDEX IF NOT EXISTS idx_universal_doc_batch_items_tenant_id ON universal_doc_batch_items(tenant_id);

CREATE TABLE IF NOT EXISTS universal_doc_bindings (
    id           VARCHAR(36) PRIMARY KEY,
    tenant_id    BIGINT NOT NULL,
    batch_id     VARCHAR(36) NOT NULL,
    target_kb_id VARCHAR(36) NOT NULL,
    created_at   TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_universal_doc_bindings_tenant_id ON universal_doc_bindings(tenant_id);
CREATE INDEX IF NOT EXISTS idx_universal_doc_bindings_target_kb ON universal_doc_bindings(target_kb_id);
CREATE UNIQUE INDEX IF NOT EXISTS uq_universal_batch_kb ON universal_doc_bindings(batch_id, target_kb_id);

CREATE UNIQUE INDEX IF NOT EXISTS uq_knowledge_bases_universal_docs
    ON knowledge_bases(tenant_id)
    WHERE name = '__universal_docs__' AND is_temporary = true AND deleted_at IS NULL;
