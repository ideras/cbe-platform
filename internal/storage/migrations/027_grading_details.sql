-- What a student reads of a TODO, as the exam's grade program wrote it: a JSON list of blocks. NULL when it wrote none, and the report is
-- then made from the log. details_problem says why the blocks it wrote were left out.
ALTER TABLE workspace_grading_results ADD COLUMN details TEXT;
ALTER TABLE workspace_grading_results ADD COLUMN details_problem TEXT NOT NULL DEFAULT '';
