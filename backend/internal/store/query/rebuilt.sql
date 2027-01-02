-- name: AddRebuilt :exec
-- AddRebuilt adds a piece of software that a build made again.
INSERT INTO rebuilt (part, software, ms) VALUES (@part, @software, @ms);

-- name: MadeAgain :many
-- MadeAgain lists the software that the past runs of a project made again for one kind of machine, the longest in an average
-- run first. Only the builds for that kind are looked at. A run counts if each of them that started told what it made again
-- and how long that took, and half as much for every 7 days that it started before the latest one that counts. The products
-- of the project, for whatever kind, are left out. Each row has how many runs had a build and how many of them count; where
-- nothing was made again there is one row, without software.
WITH built AS (
    SELECT run.id, run.started, bool_and(part.rebuilt IS NOT NULL AND NOT EXISTS (
            SELECT FROM rebuilt WHERE rebuilt.part = part.id AND rebuilt.ms IS NULL
        )) AS told
    FROM run
    JOIN job ON job.id = run.job
    JOIN part ON part.run = run.id AND part.kind = 'build' AND part.state <> 'notrun'
        AND coalesce(part.machine, '-') = @machine::text
    WHERE job.project = @project AND run.ended IS NOT NULL
    GROUP BY run.id
), weighed AS (
    -- PostgreSQL refuses a power that is too small for a number.
    SELECT id, power(0.5::float8, least(extract(epoch FROM max(started) OVER () - started) / 604800, 1000)::float8) AS weight
    FROM built WHERE told
), pieces AS (
    SELECT rebuilt.software, count(DISTINCT weighed.id) AS runs,
        round(sum(weighed.weight * rebuilt.ms) / (SELECT sum(weight) FROM weighed))::bigint AS ms
    FROM weighed
    JOIN part ON part.run = weighed.id AND coalesce(part.machine, '-') = @machine::text
    JOIN rebuilt ON rebuilt.part = part.id
    WHERE NOT EXISTS (
        SELECT FROM product
        JOIN part AS maker ON maker.id = product.part AND maker.state <> 'notrun'
        JOIN run ON run.id = maker.run AND run.ended IS NOT NULL
        JOIN job ON job.id = run.job
        WHERE job.project = @project AND product.name = rebuilt.software
    )
    GROUP BY rebuilt.software
)
SELECT (SELECT count(*) FROM built)::bigint AS built, (SELECT count(*) FROM weighed)::bigint AS counted,
    coalesce(pieces.software, '')::text AS software, coalesce(pieces.ms, 0)::bigint AS ms, coalesce(pieces.runs, 0)::bigint AS runs
FROM (SELECT) AS always
LEFT JOIN pieces ON true
ORDER BY pieces.ms DESC, pieces.software COLLATE "C";
