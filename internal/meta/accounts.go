package meta

import (
	"context"
	"errors"
)

// AccountDeletion is an account's request to delete itself (M67). The
// caller has verified who asks (session and password or identity token).
type AccountDeletion struct {
	UserID    string
	SessionID string
	// ActorUserID: an administrator deleting another account (M83);
	// SessionID is then the administrator's session. Empty: the account
	// deletes itself.
	ActorUserID string
	// DeleteAlbums also deletes the albums the account owns (30 days in
	// the trash, then purged). Without it, owning albums is an error.
	DeleteAlbums bool
	// DeleteUploads moves the photos the account uploaded to other albums
	// into those albums' trash. Without it they stay, without a name.
	DeleteUploads bool
	BeforeCommit  func() error
}

// OwnedAlbums counts what an account owns and has uploaded.
type OwnedAlbums struct {
	Albums  int // owned albums in use or archived
	Uploads int // photos in other people's albums
}

var (
	// ErrAccountGone: the account or its session ended meanwhile.
	ErrAccountGone = errors.New("account or session is not active")
	// ErrOwnsAlbums: the account owns albums and DeleteAlbums is not set.
	ErrOwnsAlbums = errors.New("account owns albums")
	// ErrLastAdmin: no other administrator with a password would remain.
	ErrLastAdmin = errors.New("last administrator")
	// ErrNoAccount: the account to delete does not exist or is deleted.
	ErrNoAccount = errors.New("no such account")
)

// Accounts deletes accounts.
type Accounts interface {
	// AccountHoldings counts what DeleteAccount would affect, with
	// ErrLastAdmin when the account cannot be deleted.
	AccountHoldings(ctx context.Context, userID string) (OwnedAlbums, error)
	// DeleteAccount deletes the account in one transaction: ErrAccountGone,
	// ErrLastAdmin, ErrOwnsAlbums.
	DeleteAccount(ctx context.Context, d AccountDeletion) error
}
