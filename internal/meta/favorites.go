package meta

import "context"

// Favorite is a photo in the caller's own collection.
type Favorite struct {
	FolderID string
	AssetID  string
	At       string // when it was added
}

// FavoritePage is one page of favorites, the latest added first.
type FavoritePage struct {
	Items   []Favorite // never nil
	HasMore bool
	Next    SocialCursor
}

// Favorites stores each person's own favorites (migration 0023). Nobody
// else sees them: no change event, no activity, no audit row.
type Favorites interface {
	// SetFavorite adds or removes asset c.TargetID of the folder in
	// c.ActorID's favorites and returns when it was added ("" when it is
	// not a favorite) and whether anything changed. The asset must be in the
	// folder and visible to the caller (ErrAssetNotFound).
	SetFavorite(ctx context.Context, c AlbumChange, favorite bool) (at string, changed bool, err error)
	// ListFavorites returns the caller's favorites in the folders it can
	// read now and on assets it may see now, the latest added first, after
	// the cursor. ErrInvalidLimit.
	ListFavorites(ctx context.Context, userID string, before SocialCursor, limit int) (FavoritePage, error)
}
