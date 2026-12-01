package httpapi

import (
	"net/http"
	"time"

	"github.com/aaaicu/withalbum/internal/authz"
)

// Favorites (M73): a person's own collection of photos, on the server so
// that it follows the account to another phone. Nobody else sees it.

var favoriteLimit = limitClass{name: "favorite", burst: 120, every: 500 * time.Millisecond}

// maxFavoritesLimit bounds one page of GET /me/favorites.
const maxFavoritesLimit = 500

func (s *Server) favoriteRoutes(rt *router) {
	const asset = "/api/v1/folders/{folderID}/assets/{assetID}/favorite"
	rt.handleAlbum("PUT "+asset, s.setFavorite(true))
	rt.handleAlbum("DELETE "+asset, s.setFavorite(false))
	rt.handle("GET /api/v1/me/favorites", s.listFavorites)
}

// setFavorite: PUT or DELETE .../favorite, idempotent; both answer 200.
func (s *Server) setFavorite(favorite bool) albumHandler {
	return func(w http.ResponseWriter, r *http.Request, a albumRequest) {
		if !s.rateOK(w, a.P.UserID, favoriteLimit) || !s.storageReady(w) {
			return
		}
		assetID := r.PathValue("assetID")
		at, changed, err := s.favorites.SetFavorite(r.Context(), s.change(a, authz.ListAlbumAssets, assetID), favorite)
		if err != nil {
			socialError(w, "set favorite", err)
			return
		}
		jsonReply(w, 200, map[string]any{"folder_id": a.Folder.Folder.ID, "asset_id": assetID, "favorite": at != "",
			"favorited_at": optString(at), "changed": changed})
	}
}

// listFavorites: GET /me/favorites?cursor=&limit=, the latest added first,
// only what the caller can see now.
func (s *Server) listFavorites(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	cur, limit, ok := socialPageUpTo(w, r, maxFavoritesLimit)
	if !ok {
		return
	}
	page, err := s.favorites.ListFavorites(r.Context(), p.UserID, cur, limit)
	if err != nil {
		metaReadFailed(w, err)
		return
	}
	items := make([]map[string]string, 0, len(page.Items))
	for _, f := range page.Items {
		items = append(items, map[string]string{"folder_id": f.FolderID, "asset_id": f.AssetID, "favorited_at": f.At})
	}
	next := ""
	if page.HasMore {
		next = encodeSocialCursor(page.Next)
	}
	jsonReply(w, 200, map[string]any{"items": items, "next_cursor": next, "has_more": page.HasMore})
}
