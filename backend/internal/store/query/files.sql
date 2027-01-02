-- name: DropFiles :exec
-- DropFiles deletes the list of files of a run.
DELETE FROM file WHERE run = @run;

-- name: AddFile :exec
-- AddFile adds a file to a run.
INSERT INTO file (run, ord, path, size, image, gone) VALUES (@run, @ord, @path, @size, @image, @gone);

-- name: FilesOf :many
-- FilesOf lists the files of a run in their order.
SELECT * FROM file WHERE run = @run ORDER BY ord;

-- name: MarkRun :one
-- MarkRun says whether the log of a run is gone, and gives the run's id.
UPDATE run SET log_gone = @gone
FROM job
WHERE job.id = run.job AND job.name = @job AND run.number = @number AND run.started = @started
RETURNING run.id;

-- name: MarkFiles :exec
-- MarkFiles says which files of a run are gone; the others are there.
UPDATE file SET gone = path = ANY(@paths::text[]) WHERE run = @run;
