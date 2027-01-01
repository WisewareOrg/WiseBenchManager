-- The digests stored so far were made another way: compared with new ones, every input of a task would read as changed.
DELETE FROM signature;

-- What a build was made from can be read now, and so can the commit of an image that a run only tested, so each run is read
-- again as far as Jenkins has it.
UPDATE run SET complete = false;
