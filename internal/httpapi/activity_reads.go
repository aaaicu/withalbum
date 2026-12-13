package httpapi

import (
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"time"

	"github.com/aaaicu/withalbum/internal/meta"
)

// Activity read marks (2026-12-14, activity_read): what the caller has read
// in GET /me/activity, on the server so that a new install or another phone
// does not show it as new again. Nobody else sees them.

const (
	// activityReadKeep: read marks of items older than this are forgotten
	// (the apps show read items for two weeks).
	activityReadKeep = 14 * 24 * time.Hour
	// maxActivityReadItems: items kept per person, newest first.
	maxActivityReadItems = 500
	// maxActivityReadBatch: items in one POST.
	maxActivityReadBatch = 200
	maxActivityReadBody  = 64 << 10
	activityTimeLayout   = "2006-01-02T15:04:05.000000000Z"
)

var activityReadLimit = limitClass{name: "activity_read", burst: 60, every: time.Second}

func (s *Server) activityReadRoutes(rt *router) {
	rt.handle("GET /api/v1/me/activity/read", s.getActivityRead)
	rt.handle("POST /api/v1/me/activity/read", s.markActivityRead)
}

type activityReadItemJSON struct {
	ID        string `json:"id"`
	CreatedAt string `json:"created_at"`
}

func activityReadReply(w http.ResponseWriter, st meta.ActivityRead) {
	items := make([]activityReadItemJSON, 0, len(st.Items))
	for _, it := range st.Items {
		items = append(items, activityReadItemJSON{ID: it.ID, CreatedAt: it.At})
	}
	jsonReply(w, 200, map[string]any{"seen_at": optString(st.SeenAt), "items": items})
}

// getActivityRead: GET /me/activity/read, the caller's read marks.
func (s *Server) getActivityRead(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	st, err := s.activityReads.ActivityRead(r.Context(), p.UserID)
	if err != nil {
		metaReadFailed(w, err)
		return
	}
	activityReadReply(w, st)
}

// activityTime reads an item time as GET /me/activity gives it (RFC 3339)
// in the stored form, so that times compare as text. A time later than
// now is taken as now: a later item must not be read before it exists.
func activityTime(v string, now time.Time) (string, bool) {
	t, err := time.Parse(time.RFC3339Nano, v)
	if err != nil {
		return "", false
	}
	if t.After(now) {
		t = now
	}
	return t.UTC().Format(activityTimeLayout), true
}

// markActivityRead: POST /me/activity/read {"seen_at", "items"}: seen_at
// (optional) marks every item at or before it read and only moves forward;
// items (at most 200) are read one by one. Answers the marks afterwards.
func (s *Server) markActivityRead(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	if !s.rateOK(w, p.UserID, activityReadLimit) || !s.storageReady(w) {
		return
	}
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "application/json" {
		errorReply(w, 415, "json_required")
		return
	}
	var body struct {
		SeenAt *string                `json:"seen_at"`
		Items  []activityReadItemJSON `json:"items"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, maxActivityReadBody)).Decode(&body); err != nil {
		errorReply(w, 400, "invalid_json")
		return
	}
	if len(body.Items) > maxActivityReadBatch {
		errorReply(w, 400, "too_many_items")
		return
	}
	now := time.Now()
	seen := ""
	if body.SeenAt != nil {
		var ok bool
		if seen, ok = activityTime(*body.SeenAt, now); !ok {
			errorReply(w, 400, "invalid_time")
			return
		}
	}
	items := make([]meta.ActivityReadItem, 0, len(body.Items))
	for _, it := range body.Items {
		at, ok := activityTime(it.CreatedAt, now)
		if !ok {
			errorReply(w, 400, "invalid_time")
			return
		}
		if it.ID == "" || len(it.ID) > 200 {
			errorReply(w, 400, "invalid_item")
			return
		}
		items = append(items, meta.ActivityReadItem{ID: it.ID, At: at})
	}
	keepAfter := now.Add(-activityReadKeep).UTC().Format(activityTimeLayout)
	st, err := s.activityReads.MarkActivityRead(r.Context(), p.UserID, seen, items, keepAfter, maxActivityReadItems)
	if err != nil {
		metaReadFailed(w, err)
		return
	}
	activityReadReply(w, st)
}
