package httpapi

import (
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/aaaicu/withalbum/internal/authz"
)

// maxNickname is the longest album nickname, in characters (M108).
const maxNickname = 12

// cleanNickname trims an album nickname and checks it: at most maxNickname
// characters, no control characters. "" means the account name.
func cleanNickname(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > maxNickname {
		return "", false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return "", false
		}
	}
	return s, true
}

// setNickname: PUT /folders/{id}/nickname {"nickname": "..."} sets the
// name the caller goes by in this album (M108): comments, mentions,
// likes, activity, members and uploader show it there instead of the
// account's display name. Only one's own; "" goes back to the account
// name. 400 invalid_nickname, 409 nickname_taken (another member of the
// album goes by it). Reply {"nickname": "..."} ("" = the account name).
func (s *Server) setNickname(w http.ResponseWriter, r *http.Request, a albumRequest) {
	if !s.storageReady(w) {
		return
	}
	var req struct {
		Nickname *string `json:"nickname"`
	}
	if !decodeSocial(w, r, &req) {
		return
	}
	if req.Nickname == nil {
		errorReply(w, 400, "invalid_nickname")
		return
	}
	name, ok := cleanNickname(*req.Nickname)
	if !ok {
		errorReply(w, 400, "invalid_nickname")
		return
	}
	got, err := s.members.SetNickname(r.Context(), s.change(a, authz.GetAlbumMetadata, ""), name)
	if err != nil {
		membershipError(w, "set nickname", err)
		return
	}
	jsonReply(w, 200, map[string]string{"nickname": got})
}

// acceptNickname reads the optional {"nickname": "..."} body of an
// invitation's acceptance; no body (older clients) is "".
func acceptNickname(w http.ResponseWriter, r *http.Request) (string, bool) {
	if r.ContentLength == 0 || r.Header.Get("Content-Type") == "" {
		return "", true
	}
	var req struct {
		Nickname string `json:"nickname"`
	}
	if !decodeSocial(w, r, &req) {
		return "", false
	}
	name, ok := cleanNickname(req.Nickname)
	if !ok {
		errorReply(w, 400, "invalid_nickname")
		return "", false
	}
	return name, true
}
