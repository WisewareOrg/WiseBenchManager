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

-- name: SaveRun :exec
-- SaveRun adds a run, or replaces what is stored of it.
INSERT INTO run (job, number, started, ended, state, complete)
VALUES (@job, @number, @started, @ended, @state, @complete)
ON CONFLICT (job, number, started) DO UPDATE
SET ended = EXCLUDED.ended, state = EXCLUDED.state, complete = EXCLUDED.complete;

-- name: KnownRuns :many
-- KnownRuns lists every run that is stored.
SELECT job.name, run.number, run.started, run.complete
FROM run JOIN job ON job.id = run.job;

-- name: LoadRun :one
-- LoadRun gives what is stored of a run; its source is empty where none is known.
SELECT (CASE WHEN job.project = job.name THEN '' ELSE job.project END)::text AS source, run.ended, run.state, run.complete
FROM run JOIN job ON job.id = run.job
WHERE job.name = @job AND run.number = @number AND run.started = @started;

-- name: Projects :many
-- Projects lists the projects that have a past run, and whether their source is known.
SELECT project, bool_or(project <> name)::boolean AS sourced
FROM job
WHERE EXISTS (SELECT FROM run WHERE run.job = job.id AND run.ended IS NOT NULL)
GROUP BY project
ORDER BY project;

-- name: PastRuns :many
-- PastRuns lists past runs of a project, the newest first; they start after the run that the page before ended with.
SELECT job.name, run.number, run.started, run.ended, run.state
FROM run JOIN job ON job.id = run.job
WHERE job.project = @project AND run.ended IS NOT NULL
    AND (@newest::boolean OR (run.started, run.number, job.name) < (@started::timestamptz, @number::bigint, @job::text))
ORDER BY run.started DESC, run.number DESC, job.name DESC
LIMIT @rows;
