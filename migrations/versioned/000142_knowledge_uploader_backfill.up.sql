-- Backfill per-file uploader attribution for knowledge rows that predate
-- uploader recording (000141).
--
-- The KB activity log stores the authenticated actor of every
-- `knowledge.created` event, which is exactly the identity uploader_id would
-- have recorded, so historical documents can be attributed precisely instead
-- of staying blank forever. Synthetic API-key principals ("system-<tenant>")
-- are skipped, mirroring uploaderIDFromContext. When several creation events
-- exist for one document, the newest one wins.
WITH latest AS (
    SELECT DISTINCT ON (target_id)
           target_id,
           tenant_id,
           actor_user_id
    FROM audit_logs
    WHERE action = 'knowledge.created'
      AND target_type = 'knowledge'
      AND actor_user_id <> ''
      AND actor_user_id !~ '^system-[0-9]+$'
    ORDER BY target_id, id DESC
)
UPDATE knowledges k
SET uploader_id = latest.actor_user_id
FROM latest
WHERE k.id = latest.target_id
  AND k.tenant_id = latest.tenant_id
  AND (k.uploader_id IS NULL OR k.uploader_id = '');
