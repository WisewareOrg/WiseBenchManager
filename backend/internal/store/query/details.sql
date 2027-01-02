-- name: AddDetail :exec
-- AddDetail adds what a build did.
INSERT INTO detail (part, body) VALUES (@part, @body);

-- name: DetailsOf :many
-- DetailsOf lists what the builds of a run did, by their part.
SELECT part.key, detail.body
FROM detail
JOIN part ON part.id = detail.part
JOIN run ON run.id = part.run
JOIN job ON job.id = run.job
WHERE job.name = @job AND run.number = @number AND run.started = @started;

-- name: DetailOfBuild :one
-- DetailOfBuild gives what a build did, which is null in JSON where nothing is stored of that, and whose build it is.
SELECT coalesce(detail.body, 'null')::json AS body, part.id, job.project, coalesce(part.machine, '-')::text AS machine,
    part.layers, part.rest
FROM part
JOIN run ON run.id = part.run
JOIN job ON job.id = run.job
LEFT JOIN detail ON detail.part = part.id
WHERE job.name = @job AND run.number = @number AND run.started = @started AND part.key = @part AND part.kind = 'build';

-- name: BuildsBefore :many
-- BuildsBefore gives for each product of a past build the past build of it for the same kind of machine that started last
-- before that one, whatever came of it; a product without one is left out.
WITH built AS (
    SELECT product.name, product.part, lag(product.part) OVER (
            PARTITION BY product.name
            ORDER BY coalesce(part.started, run.started), run.started, run.number, job.name, part.ord
        ) AS before
    FROM product
    JOIN part ON part.id = product.part
    JOIN run ON run.id = part.run
    JOIN job ON job.id = run.job
    WHERE job.project = @project AND coalesce(part.machine, '-') = @machine::text AND run.ended IS NOT NULL
        AND part.state <> 'notrun'
)
SELECT built.name, job.name AS job, run.number, run.started AS run_started, EXISTS (
        SELECT FROM run AS newer WHERE newer.job = run.job AND newer.number = run.number AND newer.started > run.started
    ) AS older, part.key, part.layers
FROM built
JOIN part ON part.id = built.before
JOIN run ON run.id = part.run
JOIN job ON job.id = run.job
WHERE built.part = @build::bigint;
