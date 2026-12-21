package store

import "context"

// ClaimSQL is the query Claim uses to pick a job, for plan tests.
const ClaimSQL = claimSQL

// The queries Duplicates uses, for plan tests.
var (
	DuplicatesSQL        = duplicatesSQL
	DuplicatesByOwnerSQL = duplicatesByOwnerSQL
)

// ClaimCommentSQL is the query ClaimGitHubComment uses, for plan tests.
const ClaimCommentSQL = claimCommentSQL

const SignPendingSQL = signPendingSQL

// MigrateTo applies the migrations up to the one named upTo.
func (s *Store) MigrateTo(ctx context.Context, upTo string) error { return s.migrate(ctx, upTo) }
