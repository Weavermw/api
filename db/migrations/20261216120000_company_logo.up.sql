-- Company logos are stored inline as data: URIs so they render in <img> tags
-- without an authenticated file fetch. 512 KB raw images base64 to under
-- 1 MB, well inside MEDIUMTEXT.

ALTER TABLE companies MODIFY logo_url MEDIUMTEXT NULL;
