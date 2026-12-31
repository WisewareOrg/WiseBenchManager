-- name: SaveJob :one
-- SaveJob adds a job, or keeps the one there is, and gives its id. The job has the source of its newest run that has one.
INSERT INTO job (name, project)
VALUES (@name, coalesce(nullif(@source::text, ''), @name))
ON CONFLICT (name) DO UPDATE SET project = CASE
    WHEN @source::text = '' THEN job.project
    WHEN job.project <> job.name AND EXISTS (
        SELECT FROM run WHERE run.job = job.id AND run.started > @started::timestamptz AND run.complete
    ) THEN job.project
    ELSE EXCLUDED.project
END
RETURNING id;

-- name: SaveRun :one
-- SaveRun adds a run, or replaces what is stored of it, and gives its id.
INSERT INTO run (job, number, started, ended, state, commit_id, complete)
VALUES (@job, @number, @started, @ended, @state, @commit_id, @complete)
ON CONFLICT (job, number, started) DO UPDATE
SET ended = EXCLUDED.ended, state = EXCLUDED.state, commit_id = EXCLUDED.commit_id, complete = EXCLUDED.complete
RETURNING id;

-- name: KnownRuns :many
-- KnownRuns lists every run that is stored.
SELECT job.name, run.number, run.started, run.complete
FROM run JOIN job ON job.id = run.job;

-- name: LoadRun :one
-- LoadRun gives what is stored of a run; its source is empty where none is known.
SELECT run.id, (CASE WHEN job.project = job.name THEN '' ELSE job.project END)::text AS source, run.ended, run.state,
    run.commit_id, run.complete
FROM run JOIN job ON job.id = run.job
WHERE job.name = @job AND run.number = @number AND run.started = @started;

-- name: FindRun :one
-- FindRun gives the start of the past run of a number that began in a second, or of the newest one when that is null.
SELECT run.started
FROM run JOIN job ON job.id = run.job
WHERE job.name = @job AND run.number = @number AND run.ended IS NOT NULL
    AND (sqlc.narg(second)::bigint IS NULL OR floor(extract(epoch FROM run.started)) = sqlc.narg(second)::bigint)
ORDER BY run.started DESC
LIMIT 1;

-- name: Projects :many
-- Projects lists the projects that have a past run, whether their source is known, and the kinds of machine of their
-- parts: `-` stands for one that is not known, and for a project without any.
SELECT job.project, bool_or(job.project <> job.name)::boolean AS sourced,
    coalesce(array_agg(DISTINCT coalesce(part.machine, '-')) FILTER (WHERE part.id IS NOT NULL), '{-}')::text[] AS machines
FROM job
JOIN run ON run.job = job.id AND run.ended IS NOT NULL
LEFT JOIN part ON part.run = run.id
GROUP BY job.project
ORDER BY job.project;
