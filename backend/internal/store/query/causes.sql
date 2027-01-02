-- name: KeepGraph :exec
-- KeepGraph stores the dependencies in a build of a run.
INSERT INTO graph (run, part, body) VALUES (@run, @part, @body)
ON CONFLICT (run, part) DO UPDATE SET body = EXCLUDED.body;

-- name: GraphOfBuild :one
-- GraphOfBuild gives the dependencies in a build, which are null in JSON where they are not stored.
SELECT coalesce(graph.body, 'null')::json AS body
FROM part
JOIN run ON run.id = part.run
JOIN job ON job.id = run.job
LEFT JOIN graph ON graph.run = part.run AND graph.part = part.key
WHERE job.name = @job AND run.number = @number AND run.started = @started AND part.key = @part AND part.kind = 'build';

-- name: KeepSignatures :exec
-- KeepSignatures stores the signatures of a build of a run.
INSERT INTO signature (run, part, body) VALUES (@run, @part, @body)
ON CONFLICT (run, part) DO UPDATE SET body = EXCLUDED.body;

-- name: DropSignatures :exec
-- DropSignatures deletes the signatures that no later build is compared with: a build that passed left nothing unmade, so of
-- each product for each kind of machine the last two such builds are kept, and every build since.
DELETE FROM signature USING (
    SELECT made.run, made.part
    FROM (
        SELECT signature.run, signature.part, count(*) FILTER (WHERE part.state = 'passed') OVER (
                PARTITION BY job.project, part.machine, product.name
                ORDER BY coalesce(part.started, run.started) DESC, run.started DESC, run.number DESC, job.name DESC, part.ord DESC
                ROWS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING
            ) AS passed_since
        FROM signature
        JOIN run ON run.id = signature.run
        JOIN job ON job.id = run.job
        JOIN part ON part.run = signature.run AND part.key = signature.part
        LEFT JOIN product ON product.part = part.id
    ) AS made
    GROUP BY made.run, made.part
    HAVING min(made.passed_since) >= 2
) AS old
WHERE signature.run = old.run AND signature.part = old.part;

-- name: SignedBuilds :many
-- SignedBuilds lists the past builds of a project for one kind of machine that began before a time and whose signatures are
-- stored, the latest first, but for those of one run.
SELECT signature.run, signature.part, part.state, coalesce(part.started, run.started)::timestamptz AS since,
    coalesce(detail.body, 'null')::json AS detail
FROM signature
JOIN run ON run.id = signature.run
JOIN job ON job.id = run.job
JOIN part ON part.run = signature.run AND part.key = signature.part
LEFT JOIN detail ON detail.part = part.id
WHERE job.project = @project AND coalesce(part.machine, '-') = @machine::text AND run.ended IS NOT NULL
    AND coalesce(part.started, run.started) < @before::timestamptz
    AND NOT (job.name = @job AND run.number = @number AND run.started = @started)
ORDER BY since DESC, run.started DESC, run.number DESC, job.name DESC, part.ord DESC;

-- name: SignaturesOf :one
-- SignaturesOf gives the signatures of a build.
SELECT body FROM signature WHERE run = @run AND part = @part;
