-- What a deleted workspace exam leaves outside the database: its students' containers and terminal transcripts, and stored files.
-- Deleting the exam lists them here, in the same transaction, and the server removes them afterwards, trying again until it can.
CREATE TABLE deleted_workspace_sessions (
    session_id TEXT PRIMARY KEY NOT NULL
);
-- manifest is 1 when the file is a manifest, which names the files that go with it. A file another exam still uses is kept.
CREATE TABLE deleted_workspace_blobs (
    hash TEXT NOT NULL,
    manifest INTEGER NOT NULL,
    PRIMARY KEY (hash, manifest)
);
