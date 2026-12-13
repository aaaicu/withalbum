package meta

import "context"

// ActivityReadItem is one activity item read on its own: its ID and its
// time (the item's created_at, used to forget it after a while).
type ActivityReadItem struct {
	ID string
	At string
}

// ActivityRead is what a person has read in their activity feed: every
// item at or before SeenAt ("" = nothing yet), and Items after it.
type ActivityRead struct {
	SeenAt string
	Items  []ActivityReadItem // never nil, oldest first
}

// ActivityReads keeps each person's read marks of GET /me/activity on the
// server (migration 0034), so that they follow the account to a new
// install or another phone. Nobody else sees them: no change event, no
// audit row.
type ActivityReads interface {
	// ActivityRead returns userID's read marks.
	ActivityRead(ctx context.Context, userID string) (ActivityRead, error)
	// MarkActivityRead merges marks and returns the result. SeenAt only
	// moves forward ("" leaves it); items at or before it are dropped, as
	// are items at or before keepAfter; at most maxItems newest stay.
	MarkActivityRead(ctx context.Context, userID string, seenAt string, items []ActivityReadItem, keepAfter string, maxItems int) (ActivityRead, error)
}
