CREATE TABLE file (
    run bigint NOT NULL REFERENCES run ON DELETE CASCADE,
    ord bigint NOT NULL,
    path text NOT NULL,
    size bigint,
    gone boolean NOT NULL DEFAULT false,
    PRIMARY KEY (run, ord)
);
COMMENT ON TABLE file IS 'File is a file that a run kept; it is gone once Jenkins no longer has it.';

-- Until the list of files of a run has been read, nobody knows whether it had some.
ALTER TABLE run ALTER COLUMN files_gone_early DROP DEFAULT, ALTER COLUMN files_gone_early DROP NOT NULL;
UPDATE run SET files_gone_early = NULL, complete = false;
