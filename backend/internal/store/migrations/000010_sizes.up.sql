-- Both are of an image that came about: its installed size in bytes, and its software by recipe, each with its version and
-- the installed size of all its packages together. They are null where they were not recorded.
ALTER TABLE product ADD COLUMN bytes bigint, ADD COLUMN pieces json;

-- The sizes may be gone in Jenkins, but the versions are stored.
UPDATE product SET pieces = (
    SELECT coalesce(json_agg(json_build_object('software', piece.software, 'version', piece.version, 'bytes', null)), '[]')
    FROM (
        SELECT package ->> 'software' AS software,
            string_agg(DISTINCT (package ->> 'version') COLLATE "C", ', ' ORDER BY (package ->> 'version') COLLATE "C") AS version
        FROM json_array_elements(product.software) AS package
        GROUP BY package ->> 'software'
    ) AS piece
) WHERE software IS NOT NULL;

-- The runs stored so far lack installed sizes, so each is read again as far as Jenkins has it.
UPDATE run SET complete = false;
