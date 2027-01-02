-- name: DropParts :exec
-- DropParts deletes the parts of a run, with their results.
DELETE FROM part WHERE run = @run;

-- name: AddPart :one
-- AddPart adds a part to a run and gives its id.
INSERT INTO part (run, key, ord, inside, kind, machine, label, state, started, ended, commit_id, wanted, found, rebuilt, layers, rest)
VALUES (@run, @key, @ord, @inside, @kind, @machine, @label, @state, @started, @ended, @commit_id, @wanted, @found, @rebuilt,
    @layers, @rest)
RETURNING id;

-- name: AddResult :exec
-- AddResult adds a result to a test run.
INSERT INTO result (part, ord, test, file, name, requirement, outcome, started, ms, reason)
VALUES (@part, @ord, @test, @file, @name, @requirement, @outcome, @started, @ms, @reason);

-- name: AddValue :exec
-- AddValue adds a value to a result.
INSERT INTO value (part, result, ord, name, value, unit, max, max_requirement, min, min_requirement)
VALUES (@part, @result, @ord, @name, @value, @unit, @max, @max_requirement, @min, @min_requirement);

-- name: PartsOf :many
-- PartsOf lists the parts of a run in their order, each with the message of its commit.
SELECT sqlc.embed(part), commit_message.message
FROM part
LEFT JOIN commit_message ON commit_message.id = part.commit_id
WHERE part.run = @run
ORDER BY part.kind, part.ord;

-- name: ResultsOf :many
-- ResultsOf lists the results of some test runs in the order the tests ran.
SELECT * FROM result WHERE part = ANY(@parts::bigint[]) ORDER BY part, ord;

-- name: ValuesOf :many
-- ValuesOf lists the values that the tests of some test runs measured, those of a test in their order.
SELECT * FROM value WHERE part = ANY(@parts::bigint[]) ORDER BY part, result, ord;

-- name: PastParts :many
-- PastParts lists what started in past runs of a project, of one kind of part and for one kind of machine, the newest
-- first; the list goes on after the row that the page before ended with. Among builds, a run that failed before anything
-- in it started has a row of its own, without a part.
SELECT job.name, run.number, run.started AS run_started, run.ended AS run_ended, run.state AS run_state,
    run.commit_id AS run_commit, EXISTS (
        SELECT FROM run AS newer WHERE newer.job = run.job AND newer.number = run.number AND newer.started > run.started
    ) AS older, coalesce(part.ord, 0)::bigint AS place, coalesce(part.started, run.started)::timestamptz AS since,
    part.id, part.key, part.inside, part.label, part.state, part.started, part.ended, part.commit_id, part.wanted, part.found,
    part.rebuilt, part.rest, of_run.message AS run_message, of_part.message
FROM run
JOIN job ON job.id = run.job
LEFT JOIN part ON part.run = run.id AND part.state <> 'notrun'
LEFT JOIN commit_message AS of_run ON of_run.id = run.commit_id
LEFT JOIN commit_message AS of_part ON of_part.id = part.commit_id
WHERE job.project = @project AND run.ended IS NOT NULL
    AND (part.kind = @kind::text AND coalesce(part.machine, '-') = @machine::text OR part.id IS NULL AND run.state = 'failed' AND @kind::text = 'build')
    AND (@newest::boolean OR (coalesce(part.started, run.started), run.started, run.number, job.name, coalesce(part.ord, 0))
        < (@since::timestamptz, @started::timestamptz, @number::bigint, @job::text, @place::bigint))
ORDER BY since DESC, run.started DESC, run.number DESC, job.name DESC, place DESC
LIMIT @rows;
