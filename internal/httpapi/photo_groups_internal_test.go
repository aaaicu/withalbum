package httpapi

import (
	"testing"

	"github.com/aaaicu/withalbum/internal/meta"
)

// M144: a copy made in another folder is not proposed for deletion.
func TestWithoutFolderCopies(t *testing.T) {
	p := func(id, sha, place string) meta.AlbumPhoto {
		return meta.AlbumPhoto{AssetID: id, SHA256: sha, SubfolderID: place}
	}
	got := ""
	for _, x := range withoutFolderCopies([]meta.AlbumPhoto{p("1", "a", ""), p("2", "b", "x"), p("3", "a", "x"), p("4", "a", ""), p("5", "b", "")}) {
		got += x.AssetID
	}
	if got != "124" {
		t.Fatalf("left %s", got)
	}
}
