-- A worker claims the oldest job that can run. Done and failed jobs pile
-- up over time, and with a long queue Postgres walked the primary key past
-- every finished job on each claim (167 ms with a million done jobs and
-- 200000 queued). This index holds only the jobs that can still run, so a
-- claim reads a few pages however many jobs have finished.
CREATE INDEX jobs_active_id_idx ON jobs (id) WHERE state IN ('queued', 'running');
