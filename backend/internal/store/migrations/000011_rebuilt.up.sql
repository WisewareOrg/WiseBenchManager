CREATE TABLE rebuilt (
    part bigint NOT NULL REFERENCES part ON DELETE CASCADE,
    software text NOT NULL,
    ms bigint,
    PRIMARY KEY (part, software)
);
COMMENT ON TABLE rebuilt IS 'Rebuilt is a piece of software that a build made again; ms is null where the times of its steps were not recorded.';

-- Jenkins may no longer have what told of it, but the detail of each build is stored.
INSERT INTO rebuilt (part, software, ms)
SELECT detail.part, piece ->> 'software', (piece ->> 'ms')::bigint
FROM detail, json_array_elements(CASE json_typeof(detail.body -> 'rebuilt') WHEN 'array' THEN detail.body -> 'rebuilt' ELSE '[]' END) AS piece;
UPDATE part SET rebuilt = json_array_length(detail.body -> 'rebuilt')
FROM detail WHERE detail.part = part.id AND json_typeof(detail.body -> 'rebuilt') = 'array';

-- A build that broke down before its first step did not say so, so each run is read again as far as Jenkins has it.
UPDATE run SET complete = false;
