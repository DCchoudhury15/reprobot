-- Results a worker left for `reprobot signer` (worker --sign-later): the
-- exact JSON to sign, as text so it stays byte for byte. The signer moves
-- each into its envelope column and clears it, so a row with a payload is
-- one still waiting to be signed.
ALTER TABLE results
    ADD COLUMN payload text,
    ADD COLUMN fix_payload text,
    ADD COLUMN bisect_payload text;

CREATE INDEX results_unsigned_idx ON results (report_id) WHERE payload IS NOT NULL;
