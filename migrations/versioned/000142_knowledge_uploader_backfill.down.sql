-- Data backfill only. Reverting would erase attribution that cannot be
-- distinguished from uploader ids recorded at creation time, so this is a
-- deliberate no-op.
SELECT 1;
