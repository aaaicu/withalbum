package httpapi_test

import (
	"fmt"
	"io"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aaaicu/withalbum/internal/httpapi"
)

// silentPhone sends the head and the first n bytes of a chunk and then
// nothing more, like a phone that left the Wi-Fi: the connection stays open
// and no error ever reaches the server.
func silentPhone(t *testing.T, addr, token, path string, offset int64, chunk []byte, n int) net.Conn {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	fmt.Fprintf(conn, "PATCH %s HTTP/1.1\r\nHost: 127.0.0.1\r\nAuthorization: Bearer %s\r\nUpload-Offset: %d\r\nX-Chunk-SHA256: %s\r\nContent-Length: %d\r\n\r\n",
		path, token, offset, shaHex(chunk), len(chunk))
	if _, err := conn.Write(chunk[:n]); err != nil {
		t.Fatal(err)
	}
	return conn
}

// TestUploadTakesOverFromSilentPhone (M129, found with an Android phone
// image that lost its Wi-Fi in the middle of a movie): the request of the
// lost connection kept the session, and every attempt to go on over the new
// network was refused as busy until TCP gave the old one up.
func TestUploadTakesOverFromSilentPhone(t *testing.T) {
	defer httpapi.SetUploadStall(30*time.Second, 300*time.Millisecond)()
	env := newContractEnv(t, openSQLiteStore)
	srv := httptest.NewServer(env.Handler)
	defer srv.Close()
	fid := createFolder(t, env.Handler, "v")["id"].(string)
	c := sessionClient{t: t, h: env.Handler, folder: fid}
	body := randomBytes(t, 3<<20)
	id := wantJSON(t, "create", c.create("k", body, ""), 201)["upload_id"].(string)
	sendAll(t, c, id, body[:1<<20], 0, 1<<20)
	piece := body[1<<20 : 2<<20]
	old := silentPhone(t, srv.Listener.Addr().String(), env.Token, c.path(id), 1<<20, piece, 200_000)
	time.Sleep(100 * time.Millisecond)

	// Bytes arrived a moment ago: it may be alive, so it keeps the session.
	wantError(t, "while it runs", c.patch(id, 1<<20, piece, shaHex(piece)), 409, "upload_busy")

	time.Sleep(400 * time.Millisecond)
	start := time.Now()
	if got := offsetOf(t, c.patch(id, 1<<20, piece, shaHex(piece)), 200); got != 2<<20 {
		t.Fatalf("offset %d after the phone came back", got)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("taking over took %s", d)
	}
	// The old request is over: whatever it still sends changes nothing.
	_, _ = old.Write(piece[200_000:])
	_ = old.SetReadDeadline(time.Now().Add(5 * time.Second))
	answer, _ := io.ReadAll(old)
	if strings.Contains(string(answer), " 200 ") {
		t.Fatalf("the old request succeeded: %q", answer)
	}
	sendAll(t, c, id, body, 2<<20, 1<<20)
	wantJSON(t, "complete", c.complete(id), 201)
}

// TestCancelTakesOverFromSilentPhone: a cancelled upload is gone although
// its last request still hangs.
func TestCancelTakesOverFromSilentPhone(t *testing.T) {
	defer httpapi.SetUploadStall(30*time.Second, 50*time.Millisecond)()
	env := newContractEnv(t, openSQLiteStore)
	srv := httptest.NewServer(env.Handler)
	defer srv.Close()
	fid := createFolder(t, env.Handler, "v")["id"].(string)
	c := sessionClient{t: t, h: env.Handler, folder: fid}
	body := randomBytes(t, 1<<20)
	id := wantJSON(t, "create", c.create("k", body, ""), 201)["upload_id"].(string)
	silentPhone(t, srv.Listener.Addr().String(), env.Token, c.path(id), 0, body, 1000)
	time.Sleep(200 * time.Millisecond)
	// Another account's guess at the ID interrupts nothing.
	other := sessionClient{t: t, h: env.Handler, folder: createFolder(t, env.Handler, "w")["id"].(string)}
	wantError(t, "another folder", other.cancel(id), 404, "upload_not_found")
	if r := c.cancel(id); r.Status != 204 {
		t.Fatalf("cancel: %d %s", r.Status, r.Body)
	}
	wantError(t, "after cancel", c.get(id), 404, "upload_not_found")
}

// TestJSONBodyThatNeverEnds: a sign-in that announces more bytes than it
// sends is refused, and does not keep the connection.
func TestJSONBodyThatNeverEnds(t *testing.T) {
	defer httpapi.SetJSONBodyTimeout(300 * time.Millisecond)()
	defer httpapi.SetUploadStall(time.Hour, time.Hour)()
	env := newContractEnv(t, openSQLiteStore)
	srv := httptest.NewServer(httpapi.LimitBodies(env.Handler))
	defer srv.Close()
	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fmt.Fprintf(conn, "POST /api/v1/auth/login HTTP/1.1\r\nHost: 127.0.0.1\r\nContent-Type: application/json\r\nContent-Length: 5000\r\n\r\n%s",
		`{"login_name":"nobody","password":"wrong wrong wrong","device_name":"x","platform":"ios"}`)
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	answer, err := io.ReadAll(conn)
	if err != nil || !strings.HasPrefix(string(answer), "HTTP/1.1 400 ") || !strings.Contains(string(answer), "invalid_json") {
		t.Fatalf("%q, %v", answer, err)
	}
}

// TestSilentPhoneIsDropped: nobody goes on with the upload; the request
// ends by itself and frees the session, and an upload in one request ends
// the same way. A slow one that still sends is not cut off.
func TestSilentPhoneIsDropped(t *testing.T) {
	defer httpapi.SetUploadStall(400*time.Millisecond, time.Hour)()
	env := newContractEnv(t, openSQLiteStore)
	srv := httptest.NewServer(httpapi.LimitBodies(env.Handler))
	defer srv.Close()
	addr := srv.Listener.Addr().String()
	fid := createFolder(t, env.Handler, "v")["id"].(string)
	c := sessionClient{t: t, h: env.Handler, folder: fid}
	body := randomBytes(t, 1<<20)
	id := wantJSON(t, "create", c.create("k", body, ""), 201)["upload_id"].(string)

	closed := func(conn net.Conn) time.Duration {
		t.Helper()
		start := time.Now()
		_ = conn.SetReadDeadline(start.Add(10 * time.Second))
		if _, err := io.Copy(io.Discard, conn); err != nil {
			t.Fatalf("the server did not close the connection: %v", err)
		}
		return time.Since(start)
	}
	closed(silentPhone(t, addr, env.Token, c.path(id), 0, body, 1000))
	for what, head := range map[string]string{
		"an upload in one request": "Authorization: Bearer " + env.Token + "\r\nIdempotency-Key: s1\r\n",
		"refused before the body":  "Authorization: Bearer " + env.Token + "\r\n",
		"not signed in":            "",
	} {
		conn, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		fmt.Fprintf(conn, "POST /api/v1/folders/%s/assets HTTP/1.1\r\nHost: 127.0.0.1\r\nX-Filename: a.jpg\r\n%sContent-Length: 5000\r\n\r\nabc", fid, head)
		if d := closed(conn); d > 5*time.Second {
			t.Errorf("%s: closed after %s", what, d)
		}
	}

	slow, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer slow.Close()
	fmt.Fprintf(slow, "PATCH %s HTTP/1.1\r\nHost: 127.0.0.1\r\nAuthorization: Bearer %s\r\nUpload-Offset: 0\r\nConnection: close\r\nContent-Length: %d\r\n\r\n",
		c.path(id), env.Token, len(body))
	for off := 0; off < len(body); off += len(body) / 8 {
		time.Sleep(150 * time.Millisecond) // 1.2 s in all, never 0.4 s without a byte
		if _, err := slow.Write(body[off : off+len(body)/8]); err != nil {
			t.Fatalf("cut off at %d: %v", off, err)
		}
	}
	answer, err := io.ReadAll(slow)
	if err != nil || !strings.HasPrefix(string(answer), "HTTP/1.1 200 ") {
		t.Fatalf("slow upload: %q, %v", answer, err)
	}
	wantJSON(t, "complete", c.complete(id), 201)
}
