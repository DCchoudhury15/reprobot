-- Duplicates are the other reports of a project with the same crash
-- signature, oldest report first. The lookup joined every result with that
-- signature to its report and scanned the reports of the project, so it
-- slowed down as reports piled up (73 ms on a report page with a million
-- reports). A result now keeps its report's project, owner and time, which
-- never change, and an index hands out the oldest matches in order: the
-- lookup stops after the first ones it needs. A reporter who may read only
-- its own reports gets the same from the second index.
ALTER TABLE results ADD COLUMN project text;
ALTER TABLE results ADD COLUMN owner text;
ALTER TABLE results ADD COLUMN report_created_at timestamptz;
UPDATE results res SET project = r.project, owner = r.owner, report_created_at = r.created_at
	FROM reports r WHERE r.id = res.report_id;
CREATE INDEX results_duplicates_idx ON results (project, signature, report_created_at, report_id)
	INCLUDE (site) WHERE signature IS NOT NULL;
CREATE INDEX results_owner_duplicates_idx ON results (owner, project, signature, report_created_at, report_id)
	INCLUDE (site) WHERE signature IS NOT NULL AND owner IS NOT NULL;
-- Only the old lookup used this one.
DROP INDEX results_signature_idx;
