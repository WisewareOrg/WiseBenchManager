CREATE TABLE detail (
    part bigint PRIMARY KEY REFERENCES part ON DELETE CASCADE,
    body json NOT NULL
);
COMMENT ON TABLE detail IS 'Detail is what a build did, which only its own page asks for.';

-- The builds stored so far lack their detail, so each run is read again as far as Jenkins has it.
UPDATE run SET complete = false;
