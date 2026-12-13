-- A proctor can erase the files, saved history and terminal recordings of a finished workspace exam and keep its grades
-- (decision SLOT-8). Submissions stay, because gradings hang from them: an erased one, and the snapshot it was made from,
-- has an empty manifest_hash. erased_at says when that was done to a student's session.
ALTER TABLE workspace_sessions ADD COLUMN erased_at TEXT;
