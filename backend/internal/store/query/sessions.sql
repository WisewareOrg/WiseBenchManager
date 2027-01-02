-- name: AddSession :exec
-- AddSession adds a sign-in.
INSERT INTO sessions (token, until, used) VALUES (@token, @until, @used);

-- name: SessionOf :one
-- SessionOf gives the sign-in of a token.
SELECT * FROM sessions WHERE token = @token;

-- name: UseSession :exec
-- UseSession notes when a sign-in was last used.
UPDATE sessions SET used = greatest(used, @used) WHERE token = @token;

-- name: DropSessions :exec
-- DropSessions deletes the sign-ins of some tokens.
DELETE FROM sessions WHERE token = ANY(@tokens::bytea[]);

-- name: DropOldSessions :exec
-- DropOldSessions deletes the sign-ins that are over now, and those last used by a time, but for some.
DELETE FROM sessions WHERE (until <= @now OR used <= @unused) AND token <> ALL(@but::bytea[]);
