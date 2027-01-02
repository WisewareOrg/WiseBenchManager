-- name: HeldRuns :many
-- HeldRuns lists the past runs of a project that held a test on one kind of machine, each once for a test, the newest
-- first: of every test held there in the window of SRS021 up to the latest such run. A run that held a test twice failed it if it
-- failed once, and its label is the first by name. Of each test it gives the runs up to the last of the counted ones that
-- carried it out. Left out is a test run that named nothing but its failures, without a start or a time, and fewer tests
-- than it had.
WITH held AS (
    SELECT result.test, min(result.name)::text AS name, min(part.label COLLATE "C")::text AS label, run.id, run.job,
        run.number, run.started, job.name AS job_name,
        (CASE WHEN bool_or(result.outcome = 'failed') THEN 'failed' WHEN bool_or(result.outcome = 'error') THEN 'error'
            WHEN bool_or(result.outcome = 'passed') THEN 'passed' ELSE 'skipped' END)::text AS outcome
    FROM result
    JOIN part ON part.id = result.part
    JOIN run ON run.id = part.run
    JOIN job ON job.id = run.job
    WHERE job.project = @project AND coalesce(part.machine, '-') = @machine::text AND run.ended IS NOT NULL
        AND result.outcome IN ('passed', 'failed', 'error', 'skipped')
        AND (
            SELECT count(*) >= coalesce((part.rest ->> 'total')::bigint, 0)
                OR bool_or(named.outcome NOT IN ('failed', 'error') OR named.started IS NOT NULL OR named.ms IS NOT NULL)
            FROM result AS named WHERE named.part = part.id
        )
    GROUP BY result.test, run.id, job.name
), placed AS (
    SELECT held.*, row_number() OVER latest AS place,
        count(*) FILTER (WHERE outcome <> 'skipped') OVER latest AS carried,
        max(started) OVER (PARTITION BY test) AS last, max(started) OVER () AS until
    FROM held
    WINDOW latest AS (PARTITION BY test ORDER BY started DESC, number DESC, job_name DESC)
)
SELECT test, name, label, id AS run, job_name::text AS job, number, started, outcome, until::timestamptz AS until, EXISTS (
        SELECT FROM run AS newer WHERE newer.job = placed.job AND newer.number = placed.number AND newer.started > placed.started
    ) AS older
FROM placed
WHERE last >= until - interval '720 hours' AND carried <= @counted::bigint
ORDER BY test, place;

-- name: Measured :many
-- Measured lists what some tests measured in the past runs of a project on one kind of machine, the newest first: each
-- value as it was measured last, and as some runs measured it. Two of one test with one name and two units are two values.
WITH measured AS (
    SELECT value.part, value.result, value.ord, result.test, result.file, result.name AS test_name, run.id AS run, run.job,
        job.name AS job_name, run.number, run.started, row_number() OVER (
            PARTITION BY result.test, value.name, value.unit ORDER BY run.started DESC, run.number DESC, job.name DESC, part.ord DESC
        ) AS place
    FROM value
    JOIN result ON result.part = value.part AND result.ord = value.result
    JOIN part ON part.id = value.part
    JOIN run ON run.id = part.run
    JOIN job ON job.id = run.job
    WHERE job.project = @project AND coalesce(part.machine, '-') = @machine::text AND run.ended IS NOT NULL
        AND result.test = ANY(@tests::text[])
)
SELECT measured.test, measured.file, measured.test_name, measured.run, measured.job_name AS job, measured.number,
    measured.started, measured.place, EXISTS (
        SELECT FROM run AS newer
        WHERE newer.job = measured.job AND newer.number = measured.number AND newer.started > measured.started
    ) AS older, sqlc.embed(value)
FROM measured
JOIN value ON value.part = measured.part AND value.result = measured.result AND value.ord = measured.ord
WHERE measured.place = 1 OR measured.run = ANY(@runs::bigint[])
ORDER BY measured.test COLLATE "C", value.name COLLATE "C", value.unit COLLATE "C" NULLS FIRST, measured.place;

-- name: ResultsOfTest :many
-- ResultsOfTest lists the results of a test in the past runs of a project on one kind of machine, the oldest first.
SELECT job.name AS job, run.id AS run, run.number, run.started, EXISTS (
        SELECT FROM run AS newer WHERE newer.job = run.job AND newer.number = run.number AND newer.started > run.started
    ) AS older, result.part, part.key, result.ord, result.outcome, result.ms, result.reason
FROM result
JOIN part ON part.id = result.part
JOIN run ON run.id = part.run
JOIN job ON job.id = run.job
WHERE job.project = @project AND coalesce(part.machine, '-') = @machine::text AND run.ended IS NOT NULL
    AND result.test = @test
ORDER BY run.started, run.number, job.name, part.ord, result.ord;

-- name: LatestResults :many
-- LatestResults lists for each set of tests of a project, which goes by its label, the past test run on one kind of machine
-- that started last among those that passed or failed, with its numbers of tests. It is whole if it names every test it
-- had, which one that names none of an unknown number does not. Left out is a set whose latest one started by more than
-- the window of SRS068 before that of another.
WITH ended AS (
    SELECT DISTINCT ON (part.label) part.id, part.label, part.key, part.state, (part.rest ->> 'total')::bigint AS total,
        job.name AS job, run.job AS of_job, run.number, run.started, coalesce(part.started, run.started) AS since
    FROM part
    JOIN run ON run.id = part.run
    JOIN job ON job.id = run.job
    WHERE job.project = @project AND coalesce(part.machine, '-') = @machine::text AND run.ended IS NOT NULL
        AND part.kind = 'test' AND part.state IN ('passed', 'failed')
    ORDER BY part.label, since DESC, run.started DESC, run.number DESC, job.name DESC, part.ord DESC
), placed AS (
    SELECT ended.*, max(since) OVER () AS until FROM ended
)
SELECT placed.label, placed.key, placed.state, placed.job, placed.number, placed.started, placed.since::timestamptz AS since,
    EXISTS (
        SELECT FROM run AS newer
        WHERE newer.job = placed.of_job AND newer.number = placed.number AND newer.started > placed.started
    ) AS older, (count(result.test) >= coalesce(placed.total, 1))::boolean AS whole,
    count(*) FILTER (WHERE result.outcome = 'passed') AS passed,
    count(*) FILTER (WHERE result.outcome IN ('failed', 'error')) AS failed
FROM placed
LEFT JOIN result ON result.part = placed.id
WHERE placed.since >= placed.until - interval '720 hours'
GROUP BY placed.id, placed.label, placed.key, placed.state, placed.total, placed.job, placed.of_job, placed.number, placed.started,
    placed.since
ORDER BY placed.label COLLATE "C";
