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
SELECT coalesce(detail.body, 'null')::json AS body, part.id, job.project, coalesce(part.machine, '-')::text AS machine
FROM part
JOIN run ON run.id = part.run
JOIN job ON job.id = run.job
LEFT JOIN detail ON detail.part = part.id
WHERE job.name = @job AND run.number = @number AND run.started = @started AND part.key = @part AND part.kind = 'build';
