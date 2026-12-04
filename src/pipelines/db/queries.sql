-- name: ListAtmotubes :many
select s.id as sensor_id,
       (s.properties->>'atmotube_id')::text as atmotube_id,
       (c.properties->>'api_key')::text as api_key
from data.sensors s
join auth.credentials c on s.credential_id = c.id
where s.sensor_type = 'ATMOTUBE_PRO'
  and jsonb_typeof(s.properties->'atmotube_id') = 'string'
  and s.properties->>'atmotube_id' ~ '[^[:space:]]'
  and jsonb_typeof(c.properties->'api_key') = 'string'
  and c.properties->>'api_key' ~ '[^[:space:]]';

-- name: ListAtmotubePRO2 :many
select s.id as sensor_id,
       coalesce(s.properties->>'atmotube_id', '')::text as atmotube_id,
       (c.properties->>'api_key')::text as api_key
from data.sensors s
join auth.credentials c on s.credential_id = c.id
where s.sensor_type = 'ATMOTUBE_PRO_2'
  and jsonb_typeof(c.properties->'api_key') = 'string'
  and nullif(btrim(c.properties->>'api_key'), '') is not null;

-- name: GetDataStreams :many
select id, name from data.data_streams eds
where eds.sensor_id = $1;


-- name: CreateDataStream :one
insert into data.data_streams (
    sensor_id,
    name,
    description,
    unit_of_measurement,
    properties
) values (
    $1,$2,$3,$4,$5
) returning id;

-- name: EnsurePRO2DataStream :exec
insert into data.data_streams (sensor_id, name, description, unit_of_measurement)
values ($1, $2, $3, $4)
on conflict (sensor_id, name) do nothing;


-- name: CreateLocation :one
insert into data.locations (
    geog,
    properties
) values (
    ST_SetSRID(ST_MakePoint(@lon::float, @lat::float), 4326)::geography,$1
) on conflict (geog)
do update set geog = excluded.geog
returning id;

-- name: CreateObservation :exec
insert into data.observations (
    data_stream_id,
    phenomenon_time,
    result,
    properties,
    location_id
) values (
    $1,$2,$3,$4,$5
) on conflict (data_stream_id, phenomenon_time) do nothing;

-- name: CreatePRO2Observations :exec
-- The two set-returning expressions advance together; the input arrays are paired by index.
insert into data.observations (data_stream_id, phenomenon_time, result, location_id)
select unnest(sqlc.arg(stream_ids)::bigint[]), sqlc.arg(phenomenon_time)::tstzrange,
       unnest(sqlc.arg(results)::float8[]), sqlc.narg(location_id)::bigint
on conflict (data_stream_id, phenomenon_time) do nothing;

-- name: ExecutionLog :exec
insert into log.integration_execution (
    name,
    datetime,
    value
) values (
    $1,$2,$3
);
