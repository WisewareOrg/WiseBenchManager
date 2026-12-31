CREATE TABLE job (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name text NOT NULL UNIQUE,
    project text NOT NULL
);
COMMENT ON TABLE job IS 'Job is a job of Jenkins; its project is the address of its source, or its name while none is known.';

CREATE TABLE run (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    job bigint NOT NULL REFERENCES job,
    number bigint NOT NULL,
    started timestamptz NOT NULL,
    ended timestamptz,
    state text NOT NULL,
    commit_id text,
    complete boolean NOT NULL,
    log_gone boolean NOT NULL DEFAULT false,
    files_gone_early boolean NOT NULL DEFAULT false,
    UNIQUE (job, number, started)
);
COMMENT ON TABLE run IS 'Run is a run of a job; it is past once it has ended, and complete once all that Jenkins had of it is stored.';
