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
    UNIQUE (run, key)
);
COMMENT ON TABLE part IS 'Part is a build or a test run in a run; what no question asks for is in rest.';

CREATE TABLE result (
    part bigint NOT NULL REFERENCES part ON DELETE CASCADE,
    ord bigint NOT NULL,
    test text NOT NULL,
    file text NOT NULL,
    name text NOT NULL,
    outcome text NOT NULL,
    started timestamptz,
    ms bigint,
    reason text,
    PRIMARY KEY (part, ord)
);
COMMENT ON TABLE result IS 'Result is a test of a test run; ord is its place in the order the tests ran.';
-- The name of a test can be longer than an ordinary index takes.
CREATE INDEX ON result USING hash (test);

-- The runs stored so far lack their parts, so each is read again as far as Jenkins has it.
UPDATE run SET complete = false;
