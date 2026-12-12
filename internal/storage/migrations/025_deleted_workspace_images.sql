-- The images the runner built for an exam that is deleted, by the name the runner takes (cbe-exam/EXAM:BUILD): deleting the exam lists them
-- here, in the same transaction, and the server asks the runner to remove each, trying again until it can (see 024).
CREATE TABLE deleted_workspace_images (
    image TEXT PRIMARY KEY NOT NULL
);
