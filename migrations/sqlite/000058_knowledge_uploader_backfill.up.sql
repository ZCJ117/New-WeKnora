-- Backfill per-file uploader attribution for knowledge rows that predate
-- uploader recording (000057). Mirrors
-- migrations/versioned/000142_knowledge_uploader_backfill.up.sql.
--
-- The KB activity log stores the authenticated actor of every
-- `knowledge.created` event, which is exactly the identity uploader_id would
-- have recorded. Synthetic API-key principals ("system-<tenant>") are skipped,
-- mirroring uploaderIDFromContext. When several creation events exist for one
-- document, the newest one wins.
UPDATE knowledges
SET uploader_id = (
    SELECT a.actor_user_id
    FROM audit_logs a
    WHERE a.action = 'knowledge.created'
      AND a.target_type = 'knowledge'
      AND a.target_id = knowledges.id
      AND a.tenant_id = knowledges.tenant_id
      AND a.actor_user_id <> ''
      AND a.actor_user_id NOT GLOB 'system-[0-9]*'
    ORDER BY a.id DESC
    LIMIT 1
)
WHERE (uploader_id IS NULL OR uploader_id = '')
  AND EXISTS (
    SELECT 1
    FROM audit_logs a
    WHERE a.action = 'knowledge.created'
      AND a.target_type = 'knowledge'
      AND a.target_id = knowledges.id
      AND a.tenant_id = knowledges.tenant_id
      AND a.actor_user_id <> ''
      AND a.actor_user_id NOT GLOB 'system-[0-9]*'
  );
