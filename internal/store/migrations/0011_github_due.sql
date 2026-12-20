-- A GitHub report's verdict comment is due from the time its job
-- finishes. The old lookup found due comments by joining the reports that
-- wait for a comment to every result, so it read the whole results table
-- and slowed down as reports piled up (44 ms with 300000 results). Reports
-- that never get a comment (the job failed for good, or posting ran out of
-- attempts) also stayed in its index for ever.
--
-- Now github_comment_after is set when the job finishes, moved on by each
-- try, and cleared when the comment is posted or given up. So the index
-- holds only the comments that are due or wait for a retry.
UPDATE reports r SET github_comment_after = coalesce(r.github_comment_after, x.created_at)
	FROM results x
	WHERE x.report_id = r.id AND r.github_ghsa IS NOT NULL AND r.github_commented_at IS NULL
	  AND r.github_comment_attempts < 8;
UPDATE reports SET github_comment_after = NULL
	WHERE github_commented_at IS NULL AND github_comment_attempts >= 8;
DROP INDEX reports_github_pending;
CREATE INDEX reports_github_due_idx ON reports (github_comment_after)
	WHERE github_commented_at IS NULL AND github_comment_after IS NOT NULL;
