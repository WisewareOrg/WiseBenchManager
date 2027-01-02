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
    -- Until the list of files of a run has been read, nobody knows whether it had some.
    files_gone_early boolean,
    UNIQUE (job, number, started)
);
COMMENT ON TABLE run IS 'Run is a run of a job; it is past once it has ended, and complete once all that Jenkins had of it is stored.';

CREATE TABLE commit_message (
    id text PRIMARY KEY,
    message text NOT NULL
);
COMMENT ON TABLE commit_message IS 'CommitMessage is the first line of the message of a commit, whichever run told it.';

CREATE TABLE file (
    run bigint NOT NULL REFERENCES run ON DELETE CASCADE,
    ord bigint NOT NULL,
    path text NOT NULL,
    size bigint,
    gone boolean NOT NULL DEFAULT false,
    -- It is null where the plan of the run does not say which files are images.
    image boolean,
    PRIMARY KEY (run, ord)
);
COMMENT ON TABLE file IS 'File is a file that a run kept; it is gone once Jenkins no longer has it.';

CREATE TABLE part (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    run bigint NOT NULL REFERENCES run ON DELETE CASCADE,
    key text NOT NULL,
    ord bigint NOT NULL,
    inside text,
    kind text NOT NULL,
    machine text,
    label text NOT NULL,
    state text NOT NULL,
    started timestamptz,
    ended timestamptz,
    commit_id text,
    wanted bigint,
    found bigint,
    rest json NOT NULL,
    -- How many pieces of software a build made again; null where it did not record what it made.
    rebuilt bigint,
    -- The revision of each layer by its name; null where the build did not record its layers.
    layers json,
    UNIQUE (run, key)
);
COMMENT ON TABLE part IS 'Part is a build or a test run in a run; what no question asks for is in rest.';

CREATE TABLE detail (
    part bigint PRIMARY KEY REFERENCES part ON DELETE CASCADE,
    body json NOT NULL
);
COMMENT ON TABLE detail IS 'Detail is what a build did, which only its own page asks for.';

CREATE TABLE product (
    part bigint NOT NULL REFERENCES part ON DELETE CASCADE,
    name text NOT NULL,
    image boolean NOT NULL,
    made boolean NOT NULL,
    software json,
    -- Both are of an image that came about: its installed size in bytes, and its software by recipe, each with its version and
    -- the installed size of all its packages together. They are null where they were not recorded.
    bytes bigint,
    pieces json,
    PRIMARY KEY (part, name)
);
COMMENT ON TABLE product IS 'Product is what a build makes; made says that it is an image that came about, and software what is installed in that.';

CREATE TABLE rebuilt (
    part bigint NOT NULL REFERENCES part ON DELETE CASCADE,
    software text NOT NULL,
    ms bigint,
    PRIMARY KEY (part, software)
);
COMMENT ON TABLE rebuilt IS 'Rebuilt is a piece of software that a build made again; ms is null where the times of its steps were not recorded.';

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

CREATE TABLE result (
    part bigint NOT NULL REFERENCES part ON DELETE CASCADE,
    ord bigint NOT NULL,
    test text NOT NULL,
    file text NOT NULL,
    name text NOT NULL,
    requirement text,
    outcome text NOT NULL,
    started timestamptz,
    ms bigint,
    reason text,
    PRIMARY KEY (part, ord)
);
COMMENT ON TABLE result IS 'Result is a test of a test run; ord is its place in the order the tests ran, and requirement the one it recorded.';
-- The name of a test can be longer than an ordinary index takes.
CREATE INDEX ON result USING hash (test);

CREATE TABLE value (
    part bigint NOT NULL,
    result bigint NOT NULL,
    ord bigint NOT NULL,
    name text NOT NULL,
    value double precision NOT NULL,
    unit text,
    max double precision,
    max_requirement text,
    min double precision,
    min_requirement text,
    PRIMARY KEY (part, result, ord),
    FOREIGN KEY (part, result) REFERENCES result (part, ord) ON DELETE CASCADE
);
COMMENT ON TABLE value IS 'Value is what a test measured, with its limits and the requirements behind them; result is the place of the test.';

CREATE TABLE sessions (
    token bytea PRIMARY KEY,
    until timestamptz NOT NULL,
    used timestamptz NOT NULL
);
COMMENT ON TABLE sessions IS 'Session is a sign-in: until is when it ends at the latest, and used when it was last used. The token is a hash of the one in the browser, so nobody can sign in with what is stored.';
