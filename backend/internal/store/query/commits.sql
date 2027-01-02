-- name: AddMessages :exec
-- AddMessages adds the messages of some commits, and leaves those that are there. All come in one statement and in the
-- order of the commits, so that two runs that are saved at once do not wait for each other.
INSERT INTO commit_message (id, message)
SELECT told.id, told.message
FROM (SELECT unnest(@commits::text[]) AS id, unnest(@messages::text[]) AS message) AS told
ORDER BY told.id
ON CONFLICT (id) DO NOTHING;

-- name: MessagesOf :many
-- MessagesOf gives those of some commits whose message is stored.
SELECT * FROM commit_message WHERE id = ANY(@commits::text[]);
