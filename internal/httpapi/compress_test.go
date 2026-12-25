package httpapi_test

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestCompressedLists (M133): the photo list goes out compressed to a
// client that asks for it and says the same as the plain one; small
// replies, errors, other routes and other clients get plain ones.
func TestCompressedLists(t *testing.T) {
	e := newACLEnv(t)
	for i := range 12 {
		wantJSON(t, "upload", e.as(t, "owner", "POST", "/api/v1/folders/"+e.family+"/assets", jpegBytes(t, 90+i, 70), map[string]string{"X-Filename": fmt.Sprintf("p%d.jpg", i)}), 201)
	}
	list := "/api/v1/folders/" + e.family + "/assets"
	gz := map[string]string{"Accept-Encoding": "gzip"}

	plain := e.as(t, "viewer", "GET", list, nil, nil)
	if plain.Status != 200 || plain.Header.Get("Content-Encoding") != "" || plain.Header.Get("Vary") != "Accept-Encoding" {
		t.Fatalf("plain %d %v", plain.Status, plain.Header)
	}
	small := e.as(t, "viewer", "GET", list, nil, gz)
	if small.Status != 200 || small.Header.Get("Content-Encoding") != "gzip" || small.Header.Get("Vary") != "Accept-Encoding" ||
		!strings.HasPrefix(small.Header.Get("Content-Type"), "application/json") || small.Header.Get("Content-Length") != "" {
		t.Fatalf("compressed %d %v", small.Status, small.Header)
	}
	zr, err := gzip.NewReader(bytes.NewReader(small.Body))
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(zr)
	if err != nil || !bytes.Equal(body, plain.Body) {
		t.Fatalf("the compressed list differs (%v)", err)
	}
	if len(small.Body)*2 > len(plain.Body) {
		t.Fatalf("%d bytes compressed to %d", len(plain.Body), len(small.Body))
	}

	for what, r := range map[string]reply{
		"an error":           e.as(t, "outsider", "GET", list, nil, gz),
		"a small reply":      e.as(t, "viewer", "GET", "/api/v1/folders/"+e.family+"/assets/"+e.photo+"/comments", nil, gz),
		"refused by q=0":     e.as(t, "viewer", "GET", list, nil, map[string]string{"Accept-Encoding": "br, gzip;q=0"}),
		"another route":      e.as(t, "viewer", "GET", "/api/v1/me", nil, gz),
		"a session's tokens": e.as(t, "viewer", "GET", "/api/v1/me/devices", nil, gz),
		"a picture":          e.as(t, "viewer", "GET", list+"/"+e.photo+"/preview", nil, gz),
	} {
		if r.Header.Get("Content-Encoding") != "" || len(r.Body) == 0 {
			t.Errorf("%s: %d %v", what, r.Status, r.Header)
		}
	}
	// HEAD (the same pattern) has no body to compress.
	if r := e.as(t, "viewer", "HEAD", list, nil, gz); r.Status != 200 || r.Header.Get("Content-Encoding") != "" {
		t.Fatalf("HEAD %d %v", r.Status, r.Header)
	}

	// Over a real connection, with a client that asks by itself and
	// unpacks by itself, as the app's does.
	srv := httptest.NewServer(e.Raw)
	defer srv.Close()
	req, _ := http.NewRequest("GET", srv.URL+list, nil)
	req.Header.Set("Authorization", "Bearer "+e.tokens["viewer"])
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var m struct{ Assets []json.RawMessage }
	if err := json.NewDecoder(res.Body).Decode(&m); err != nil || !res.Uncompressed || len(m.Assets) < 12 {
		t.Fatalf("over a connection: %d assets, unpacked %v, %v", len(m.Assets), res.Uncompressed, err)
	}
}
