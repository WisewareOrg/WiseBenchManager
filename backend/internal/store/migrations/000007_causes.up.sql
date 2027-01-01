-- It is null where the build did not record what it made.
ALTER TABLE part ADD COLUMN rebuilt bigint;

CREATE TABLE graph (
    run bigint NOT NULL REFERENCES run ON DELETE CASCADE,
    part text NOT NULL,
    body json NOT NULL,
    PRIMARY KEY (run, part)
);
COMMENT ON TABLE graph IS 'Graph is what the pieces of software of a build need of each other. It has no reference to the part, whose row is replaced whenever its run is saved.';

CREATE TABLE signature (
    run bigint NOT NULL REFERENCES run ON DELETE CASCADE,
    part text NOT NULL,
    body json NOT NULL,
    PRIMARY KEY (run, part)
);
COMMENT ON TABLE signature IS 'Signature is what the tasks of a build were made from. Like a graph it has no reference to the part.';

-- The builds stored so far lack their causes and dependencies, so each run is read again as far as Jenkins has it.
UPDATE run SET complete = false;
