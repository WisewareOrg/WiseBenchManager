CREATE TABLE product (
    part bigint NOT NULL REFERENCES part ON DELETE CASCADE,
    name text NOT NULL,
    image boolean NOT NULL,
    made boolean NOT NULL,
    software json,
    PRIMARY KEY (part, name)
);
COMMENT ON TABLE product IS 'Product is what a build makes; made says that it is an image that came about, and software what is installed in that.';

-- It is null where the plan of the run does not say which files are images.
ALTER TABLE file ADD COLUMN image boolean;

-- The runs stored so far lack their products, so each is read again as far as Jenkins has it.
UPDATE run SET complete = false;
