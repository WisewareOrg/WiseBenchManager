-- The builds stored so far do not say which outputs they made again, so each run is read again as far as Jenkins has it.
UPDATE run SET complete = false;
