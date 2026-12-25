package httpapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"
)

// A phone that leaves the Wi-Fi in the middle of a chunk disappears without
// a word: its connection stays half open, and the request would wait for
// the next byte until TCP gives up, minutes later, or for as long as a
// forwarder in between (Docker, the relay, the funnel) keeps its side open.
// Until then it would hold the upload session, and the phone, back over
// another network, would be refused as busy (M129).

var (
	// uploadStall ends the body of a request that brings no byte for this
	// long. The apps give up after 45 s; older ones wait longer.
	uploadStall = 2 * time.Minute
	// takeOverAfter: a request that got no byte for this long gives its
	// session to the next request for it.
	takeOverAfter = time.Second
)

// takeOverWait bounds how long a request waits for the interrupted one to
// put its bytes in order (fsync, cutting the chunk off again).
const takeOverWait = 10 * time.Second

var errInterrupted = errors.New("another request goes on with this upload")

// LimitBodies ends requests whose body stays away, for every listener. A
// handler that refuses a request does not read its body, and the HTTP
// server would then wait for it without a limit, so that anybody, signed in
// or not, could keep a connection for nothing. Uploads extend the limit
// while bytes arrive (uploadBody); JSON bodies have a shorter one.
func LimitBodies(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength != 0 {
			_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(uploadStall))
		}
		next.ServeHTTP(w, r)
	})
}

// uploadBody reads the body of an upload under these limits.
type uploadBody struct {
	r  io.Reader
	rc *http.ResponseController

	mu          sync.Mutex
	last        time.Time // when bytes last arrived
	armed       time.Time // when the read deadline was last set
	over        bool      // read to the end, or the request is finished
	interrupted bool
}

func newUploadBody(w http.ResponseWriter, r *http.Request) *uploadBody {
	return &uploadBody{r: r.Body, rc: http.NewResponseController(w), last: time.Now()}
}

func (b *uploadBody) Read(p []byte) (int, error) {
	b.mu.Lock()
	if b.interrupted {
		b.mu.Unlock()
		return 0, errInterrupted
	}
	if now := time.Now(); now.Sub(b.armed) >= min(time.Second, uploadStall/4) {
		b.armed = now
		_ = b.rc.SetReadDeadline(now.Add(uploadStall)) // no connection (a test): no limit
	}
	b.mu.Unlock()
	n, err := b.r.Read(p)
	b.mu.Lock()
	defer b.mu.Unlock()
	if n > 0 {
		b.last = time.Now()
	}
	if err == io.EOF && !b.interrupted {
		// The whole body is here: the server's own reading ahead on this
		// connection must not run into the deadline while the bytes are
		// written to the disk. (After any other error the deadline stays,
		// so that nothing waits for the rest of the body.)
		b.over = true
		_ = b.rc.SetReadDeadline(time.Time{})
	}
	return n, err
}

// finish ends the use of the connection; it says whether another request
// interrupted this one.
func (b *uploadBody) finish() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.over = true
	return b.interrupted
}

// interruptIfSilent ends the waiting read when no byte came for d.
func (b *uploadBody) interruptIfSilent(d time.Duration) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.over || time.Since(b.last) < d {
		return false
	}
	if !b.interrupted {
		if b.rc.SetReadDeadline(time.Unix(1, 0)) != nil { // long ago: the read ends now
			return false
		}
		b.interrupted = true
	}
	return true
}

// uploadLocks marks upload sessions a request is working on, so that two
// requests never append to (or complete) one session at the same time. One
// server process owns the volume, so an in-process set is enough.
type uploadLocks struct {
	mu   sync.Mutex
	busy map[string]*uploadHold
}

type uploadHold struct {
	body     *uploadBody // set while the request waits for bytes
	released chan struct{}
}

func (l *uploadLocks) acquire(id string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.busy[id] != nil {
		return false
	}
	if l.busy == nil {
		l.busy = map[string]*uploadHold{}
	}
	l.busy[id] = &uploadHold{released: make(chan struct{})}
	return true
}

func (l *uploadLocks) release(id string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if h := l.busy[id]; h != nil {
		delete(l.busy, id)
		close(h.released)
	}
}

// reading says that the request holding id waits for body (nil: no more).
func (l *uploadLocks) reading(id string, body *uploadBody) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if h := l.busy[id]; h != nil {
		h.body = body
	}
}

// takeOver acquires id from a request whose client went silent
// (takeOverAfter), after interrupting it. False when the request is alive,
// or busy with something else than waiting for its client. The caller has
// checked that the session is its own.
func (l *uploadLocks) takeOver(ctx context.Context, id string) bool {
	l.mu.Lock()
	h := l.busy[id]
	var body *uploadBody
	if h != nil {
		body = h.body
	}
	l.mu.Unlock()
	if h == nil {
		return l.acquire(id)
	}
	if body == nil || !body.interruptIfSilent(takeOverAfter) {
		return false
	}
	t := time.NewTimer(takeOverWait)
	defer t.Stop()
	select {
	case <-h.released:
	case <-t.C:
	case <-ctx.Done():
	}
	return l.acquire(id)
}
