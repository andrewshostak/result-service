BEGIN;

CREATE TYPE result_status_old AS ENUM ('not_scheduled', 'scheduled', 'scheduling_error', 'received', 'api_error', 'cancelled');

ALTER TABLE matches ADD COLUMN result_status_old result_status_old;

-- Lossy: pending/exhausted each collapsed several pre-migration statuses into one value, so this
-- picks a reasonable default rather than recovering the original.
UPDATE matches
SET result_status_old = (
    CASE result_status
        WHEN 'resolved' THEN 'received'
        WHEN 'cancelled' THEN 'cancelled'
        WHEN 'pending' THEN 'scheduled'
        WHEN 'exhausted' THEN 'not_scheduled'
    END
)::result_status_old;

ALTER TABLE matches ALTER COLUMN result_status_old SET NOT NULL;
ALTER TABLE matches ALTER COLUMN result_status_old SET DEFAULT 'not_scheduled';

ALTER TABLE matches DROP COLUMN result_status;
DROP TYPE result_status;

ALTER TYPE result_status_old RENAME TO result_status;
ALTER TABLE matches RENAME COLUMN result_status_old TO result_status;

COMMIT;
