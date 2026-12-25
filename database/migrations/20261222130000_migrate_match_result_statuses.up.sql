BEGIN;

CREATE TYPE result_status_new AS ENUM ('pending', 'resolved', 'cancelled', 'exhausted');

ALTER TABLE matches ADD COLUMN result_status_new result_status_new;

-- scheduled/api_error/scheduling_error are only still pending if some check_result_task for the
-- match hasn't fired yet; in practice nothing else resumes them, see docs/match_result_reconciliation.md.
UPDATE matches
SET result_status_new = (
    CASE
        WHEN result_status = 'received' THEN 'resolved'
        WHEN result_status = 'cancelled' THEN 'cancelled'
        WHEN result_status = 'not_scheduled' THEN 'exhausted'
        WHEN result_status IN ('scheduled', 'api_error', 'scheduling_error') THEN
            CASE
                WHEN EXISTS (
                    SELECT 1
                    FROM provider_matches pm
                    JOIN check_result_tasks crt ON crt.provider_match_id = pm.id
                    WHERE pm.match_id = matches.id AND crt.execute_at > now()
                ) THEN 'pending'
                ELSE 'exhausted'
            END
    END
)::result_status_new;

ALTER TABLE matches ALTER COLUMN result_status_new SET NOT NULL;
ALTER TABLE matches ALTER COLUMN result_status_new SET DEFAULT 'pending';

ALTER TABLE matches DROP COLUMN result_status;
DROP TYPE result_status;

ALTER TYPE result_status_new RENAME TO result_status;
ALTER TABLE matches RENAME COLUMN result_status_new TO result_status;

COMMIT;
