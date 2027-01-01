CREATE TABLE commit_message (
    id text PRIMARY KEY,
    message text NOT NULL
);
COMMENT ON TABLE commit_message IS 'CommitMessage is the first line of the message of a commit, whichever run told it.';

-- It has the revision of each layer by its name, and is null where the build did not record its layers.
ALTER TABLE part ADD COLUMN layers json;

-- The runs stored so far lack messages, warnings and layers, so each is read again as far as Jenkins has it.
UPDATE run SET complete = false;
