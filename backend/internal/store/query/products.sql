-- name: AddProduct :exec
-- AddProduct adds a product to a build.
INSERT INTO product (part, name, image, made, software, bytes, pieces)
VALUES (@part, @name, @image, @made, @software, @bytes, @pieces);

-- name: ImagesOf :many
-- ImagesOf lists the images that the builds of a run made, by name, with the part that is the build.
SELECT part.key, product.name, product.software, product.bytes
FROM product
JOIN part ON part.id = product.part
JOIN run ON run.id = part.run
JOIN job ON job.id = run.job
WHERE job.name = @job AND run.number = @number AND run.started = @started AND product.made
ORDER BY product.name COLLATE "C";

-- name: Contents :many
-- Contents gives what is installed in the images of some builds, where that was recorded.
SELECT part, name, software FROM product WHERE part = ANY(@parts::bigint[]) AND software IS NOT NULL;

-- name: Pieces :many
-- Pieces gives the software in the images of some builds, where that was recorded.
SELECT part, name, pieces FROM product WHERE part = ANY(@parts::bigint[]) AND pieces IS NOT NULL;

-- name: ImagesOfName :many
-- ImagesOfName lists the images of a name that past builds of a project made for one kind of machine, the oldest first.
SELECT job.name AS job, run.number, run.started AS run_started, EXISTS (
        SELECT FROM run AS newer WHERE newer.job = run.job AND newer.number = run.number AND newer.started > run.started
    ) AS older, coalesce(part.started, run.started)::timestamptz AS since, part.key, product.bytes, product.pieces
FROM product
JOIN part ON part.id = product.part
JOIN run ON run.id = part.run
JOIN job ON job.id = run.job
WHERE job.project = @project AND coalesce(part.machine, '-') = @machine::text AND product.name = @name
    AND run.ended IS NOT NULL AND product.made
ORDER BY since, run.started, run.number, job.name, part.ord;

-- name: PastProducts :many
-- PastProducts lists what the past builds of every project made for each kind of machine.
SELECT job.project, coalesce(part.machine, '-')::text AS machine, product.name, bool_or(product.image)::boolean AS image
FROM product
JOIN part ON part.id = product.part
JOIN run ON run.id = part.run
JOIN job ON job.id = run.job
WHERE run.ended IS NOT NULL AND part.state <> 'notrun'
GROUP BY job.project, coalesce(part.machine, '-'), product.name
ORDER BY product.name COLLATE "C";

-- name: BuildsOfProduct :many
-- BuildsOfProduct lists the past builds of a product for one kind of machine, the oldest first.
SELECT job.name AS job, run.number, run.started AS run_started, EXISTS (
        SELECT FROM run AS newer WHERE newer.job = run.job AND newer.number = run.number AND newer.started > run.started
    ) AS older, coalesce(part.started, run.started)::timestamptz AS since, part.key, part.state, part.started, part.ended,
    part.wanted, part.found
FROM product
JOIN part ON part.id = product.part
JOIN run ON run.id = part.run
JOIN job ON job.id = run.job
WHERE job.project = @project AND coalesce(part.machine, '-') = @machine::text AND product.name = @name
    AND run.ended IS NOT NULL AND part.state <> 'notrun'
ORDER BY since, run.started, run.number, job.name, part.ord;

-- name: PastImages :many
-- PastImages lists the images that past builds of a project made for one kind of machine, the newest first, each with the
-- build that made the image of that name before it, whose part is 0 when there is none: those of one build, or those after the row that the page before ended
-- with.
WITH made AS (
    SELECT product.part, product.name, product.bytes, job.name AS job, run.number, run.started AS run_started, EXISTS (
            SELECT FROM run AS newer WHERE newer.job = run.job AND newer.number = run.number AND newer.started > run.started
        ) AS older, coalesce(part.started, run.started) AS since, part.ord AS place, part.key, part.state, part.started,
        part.ended, part.commit_id, lag(product.part) OVER (
            PARTITION BY product.name
            ORDER BY coalesce(part.started, run.started), run.started, run.number, job.name, part.ord
        ) AS before
    FROM product
    JOIN part ON part.id = product.part
    JOIN run ON run.id = part.run
    JOIN job ON job.id = run.job
    WHERE job.project = @project AND coalesce(part.machine, '-') = @machine::text AND run.ended IS NOT NULL AND product.made
)
SELECT made.part, made.name, made.job, made.number, made.run_started, made.older, made.since::timestamptz AS since, made.place,
    made.key, made.state, made.started, made.ended, made.commit_id, commit_message.message, made.bytes, prior.bytes AS prior_bytes, coalesce(prior.part, 0)::bigint AS prior,
    coalesce(prior.job, '')::text AS prior_job, coalesce(prior.number, 0)::bigint AS prior_number,
    coalesce(prior.run_started, made.run_started)::timestamptz AS prior_started, coalesce(prior.older, false)::boolean AS prior_older,
    coalesce(prior.key, '')::text AS prior_key
FROM made
LEFT JOIN made AS prior ON prior.part = made.before AND prior.name = made.name
LEFT JOIN commit_message ON commit_message.id = made.commit_id
WHERE (sqlc.narg(build)::bigint IS NULL OR made.part = sqlc.narg(build)::bigint)
    AND (@newest::boolean OR (made.since, made.run_started, made.number, made.job, made.place, made.name)
        < (@since::timestamptz, @started::timestamptz, @number::bigint, @job::text, @place::bigint, @name::text))
ORDER BY made.since DESC, made.run_started DESC, made.number DESC, made.job DESC, made.place DESC, made.name DESC
LIMIT sqlc.narg(rows)::bigint;
