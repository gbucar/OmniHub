#!/bin/bash
set -euo pipefail

# Secrets must not be exposed if this init script is run with tracing enabled.
set +x

if [[ -z ${ATMOTUBE_API_KEY:-} && -z ${ATMOTUBE_V2_API_KEY:-} ]]; then
    exit 0
fi

if ! problems=$(
    ATMOTUBE_API_KEY="${ATMOTUBE_API_KEY:-}" ATMOTUBE_V2_API_KEY="${ATMOTUBE_V2_API_KEY:-}" \
        psql -X -qAt -v ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" 2>/dev/null <<'EOSQL'
SET log_parameter_max_length = 0;
SET log_parameter_max_length_on_error = 0;
-- Constraint error details can include the credential row.
SET log_error_verbosity = terse;
\getenv atmotube_api_key ATMOTUBE_API_KEY
\getenv atmotube_v2_api_key ATMOTUBE_V2_API_KEY
BEGIN;
-- Descriptions are not unique; prevent concurrent writes while checking and updating them.
LOCK TABLE auth.credentials IN SHARE ROW EXCLUSIVE MODE;

WITH supplied (description, env_name, api_key) AS (
    VALUES ('API_KEY', 'ATMOTUBE_API_KEY', $1::text),
           ('ATMOTUBE_V2_API_KEY', 'ATMOTUBE_V2_API_KEY', $2::text)
), requested AS (
    SELECT * FROM supplied WHERE api_key <> ''
), invalid_targets AS (
    SELECT r.description, r.env_name, count(c.id) AS matches
    FROM requested AS r
    LEFT JOIN auth.credentials AS c ON c.description = r.description
    GROUP BY r.description, r.env_name
    HAVING count(c.id) <> 1
), updated AS (
    UPDATE auth.credentials AS c
    SET properties = jsonb_set(c.properties, '{api_key}', to_jsonb(r.api_key))
    FROM requested AS r
    WHERE c.description = r.description AND NOT EXISTS (SELECT 1 FROM invalid_targets)
    RETURNING 1
)
SELECT (SELECT count(*) FROM updated) = (SELECT count(*) FROM requested) AS all_updated,
       coalesce((SELECT string_agg(
           CASE WHEN matches = 0 THEN
               format('No auth.credentials row with description %L. Check the target database or leave %s unset to skip this key.', description, env_name)
           ELSE
               format('Multiple auth.credentials rows with description %L. Resolve the duplicate rows before retrying %s.', description, env_name)
           END, E'\n' ORDER BY description)
           FROM invalid_targets), 'Check that each requested Atmotube credential can be updated.') AS problems
\bind :atmotube_api_key :atmotube_v2_api_key
\gset

\if :all_updated
COMMIT;
\else
ROLLBACK;
\echo :problems
\endif
EOSQL
); then
    printf '%s\n' 'ERROR: failed to update Atmotube credentials; check the database connection and schema.' >&2
    exit 1
elif [[ -n "$problems" ]]; then
    printf 'ERROR: no Atmotube credentials were updated.\n%s\n' "$problems" >&2
    exit 1
fi
