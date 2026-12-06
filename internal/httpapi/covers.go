package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	_ "image/jpeg" // cover images: JPEG
	_ "image/png"  // and PNG
	"io"
	"log"
	"net/http"
	"strconv"

	"github.com/aaaicu/withalbum/internal/authz"
	"github.com/aaaicu/withalbum/internal/meta"
)

// Album covers (M102, "album_covers"). By default an album's cover is its
// most recent photo (chosen by clients). The owner or a manager may choose
// a photo of the album or an image of its own, and go back to the default.
// Readers see the choice as "cover" in the folder JSON; a photo cover that
// is in the trash, or hidden from a viewer, is left out (default cover).

// maxCoverImage bounds an album's own cover image (the app sends it
// resized). Its pixel size is bounded too.
const (
	maxCoverImage     = 4 << 20
	maxCoverImageSide = 8192
)

func (s *Server) coverRoutes(rt *router) {
	rt.handleAlbum("PUT /api/v1/folders/{folderID}/cover", s.setCoverAsset)
	rt.handleAlbum("DELETE /api/v1/folders/{folderID}/cover", s.clearCover)
	rt.handleAlbum("PUT /api/v1/folders/{folderID}/cover/image", s.setCoverImage)
	rt.handleAlbum("GET /api/v1/folders/{folderID}/cover/image", s.getCoverImage)
}

// coverJSON is "cover" of a folder: one of the two fields.
type coverJSON struct {
	AssetID     string `json:"asset_id,omitempty"`
	ImageSHA256 string `json:"image_sha256,omitempty"`
}

// coverView is the cover p may see (nil: the default cover).
func coverView(p authz.Principal, fa meta.FolderAccess) *coverJSON {
	switch {
	case fa.Folder.CoverImageSHA != "":
		return &coverJSON{ImageSHA256: fa.Folder.CoverImageSHA}
	case fa.Folder.CoverAssetID != "" && (!fa.Folder.CoverHidden || authz.Allowed(p, authz.SeeHiddenAssets, &fa.Access)):
		return &coverJSON{AssetID: fa.Folder.CoverAssetID}
	}
	return nil
}

func (s *Server) covers(w http.ResponseWriter) (meta.AlbumCovers, bool) {
	c, ok := s.meta.(meta.AlbumCovers)
	if !ok {
		errorReply(w, 404, "not_found")
	}
	return c, ok
}

// setCoverAsset: PUT /folders/{id}/cover {"asset_id"} — a photo of the
// album (not in the trash) becomes its cover.
func (s *Server) setCoverAsset(w http.ResponseWriter, r *http.Request, a albumRequest) {
	covers, ok := s.covers(w)
	if !ok {
		return
	}
	var req struct {
		AssetID string `json:"asset_id"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.AssetID == "" {
		errorReply(w, 400, "invalid_request")
		return
	}
	if !s.storageReady(w) {
		return
	}
	fa, err := covers.SetCoverAsset(r.Context(), s.change(a, authz.SetAlbumCover, ""), req.AssetID)
	if errors.Is(err, meta.ErrAssetNotFound) {
		errorReply(w, 404, "asset_not_found")
		return
	}
	if err != nil {
		membershipError(w, "set cover", err)
		return
	}
	jsonReply(w, 200, folderView(a.P, fa))
}

// setCoverImage: PUT /folders/{id}/cover/image, the body a JPEG or PNG of
// at most 4 MB (Content-Type image/jpeg or image/png, checked against the
// bytes, which must decode).
func (s *Server) setCoverImage(w http.ResponseWriter, r *http.Request, a albumRequest) {
	covers, ok := s.covers(w)
	if !ok {
		return
	}
	declared := r.Header.Get("Content-Type")
	if declared != "image/jpeg" && declared != "image/png" {
		errorReply(w, 415, "unsupported_cover_type")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxCoverImage+1))
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) || len(body) > maxCoverImage {
		errorReply(w, 413, "cover_too_large")
		return
	}
	if err != nil {
		errorReply(w, 400, "invalid_request")
		return
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(body))
	if err != nil || "image/"+format != declared || cfg.Width <= 0 || cfg.Height <= 0 ||
		cfg.Width > maxCoverImageSide || cfg.Height > maxCoverImageSide {
		errorReply(w, 400, "invalid_cover_image")
		return
	}
	if !s.storageReady(w) {
		return
	}
	sum := sha256.Sum256(body)
	fa, err := covers.SetCoverImage(r.Context(), s.change(a, authz.SetAlbumCover, ""), body, declared, hex.EncodeToString(sum[:]))
	if err != nil {
		membershipError(w, "set cover image", err)
		return
	}
	jsonReply(w, 200, folderView(a.P, fa))
}

// clearCover: DELETE /folders/{id}/cover — back to the default cover.
func (s *Server) clearCover(w http.ResponseWriter, r *http.Request, a albumRequest) {
	covers, ok := s.covers(w)
	if !ok {
		return
	}
	if !s.storageReady(w) {
		return
	}
	fa, err := covers.ClearCover(r.Context(), s.change(a, authz.SetAlbumCover, ""))
	if err != nil {
		membershipError(w, "clear cover", err)
		return
	}
	jsonReply(w, 200, folderView(a.P, fa))
}

// getCoverImage: GET /folders/{id}/cover/image — the album's own cover
// image for readers (ETag = its SHA-256).
func (s *Server) getCoverImage(w http.ResponseWriter, r *http.Request, a albumRequest) {
	covers, ok := s.covers(w)
	if !ok {
		return
	}
	img, typ, sha, err := covers.CoverImage(r.Context(), a.Folder.Folder.ID)
	if errors.Is(err, meta.ErrCoverNotFound) {
		errorReply(w, 404, "cover_not_found")
		return
	}
	if err != nil {
		log.Printf("cover image: %v", err)
		metaReadFailed(w, err)
		return
	}
	etag := `"` + sha + `"`
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "private, no-cache")
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", typ)
	w.Header().Set("Content-Length", strconv.Itoa(len(img)))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(img)
}
