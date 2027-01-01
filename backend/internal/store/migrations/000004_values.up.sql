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

-- The runs stored so far lack their values, so each is read again as far as Jenkins has it.
UPDATE run SET complete = false;
