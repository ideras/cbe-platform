-- The grading bundle that a run used, by its hash, as workspace_exams.grading_hash names the one the exam has now. An exam's grader can be
-- replaced, and a run of another bundle than the exam's was then made by an earlier grader. No grader could be replaced until this
-- version, so every run there is was made with the bundle its exam still has.
ALTER TABLE workspace_gradings ADD COLUMN grading_hash TEXT NOT NULL DEFAULT '';
UPDATE workspace_gradings SET grading_hash = COALESCE((SELECT w.grading_hash FROM workspace_exams w JOIN sessions s ON s.exam_id = w.exam_id
	WHERE s.session_id = workspace_gradings.session_id), '');
