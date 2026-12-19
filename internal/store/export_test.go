package store

// ClaimSQL is the query Claim uses to pick a job, for plan tests.
const ClaimSQL = claimSQL

// The queries Duplicates uses, for plan tests.
var (
	DuplicatesSQL        = duplicatesSQL
	DuplicatesByOwnerSQL = duplicatesByOwnerSQL
)
