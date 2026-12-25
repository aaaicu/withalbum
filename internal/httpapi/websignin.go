package httpapi

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/aaaicu/withalbum/internal/auth/password"
	"github.com/aaaicu/withalbum/internal/auth/session"
)

// Dashboard sign-in approved in the app (M109). An account made by signing
// up with Google or Apple has no password, and Google sign-in cannot run
// in the dashboard (Google does not accept a home address such as
// https://192.168.0.20:8787 as a sign-in origin). So the browser asks for a
// sign-in and shows a six-digit code; the person types the code into the
// app they are already signed in to, sees which browser asks, and approves.
// The browser, polling with a secret only it holds, then gets an ordinary
// dashboard session of the account that approved.
//
// The code names a request, not an account: nothing about accounts is
// revealed to the browser, and typing a code can only sign a browser in to
// one's own account. Requests live in memory for five minutes and are used
// once; a restart drops them.

func (s *Server) webSignInRoutes(rt *router) {
	rt.handle("POST /api/v1/auth/web-sign-in", s.startWebSignIn)
	rt.handle("POST /api/v1/auth/web-sign-in/poll", s.pollWebSignIn)
	rt.handle("POST /api/v1/me/web-sign-ins/lookup", s.lookupWebSignIn)
	rt.handle("POST /api/v1/me/web-sign-ins/approve", s.approveWebSignIn)
	rt.handle("POST /api/v1/me/web-sign-ins/deny", s.denyWebSignIn)
}

const (
	// webSignInTTL is how long a request waits for the app.
	webSignInTTL = 5 * time.Minute
	// webSignInsPerKey and webSignInsTotal bound the waiting requests per
	// client address and in all; the oldest is dropped when full.
	webSignInsPerKey = 3
	webSignInsTotal  = 512
	webSignInCodeLen = 6
	// webSignInPoll is how often the dashboard asks (seconds).
	webSignInPoll = 2
)

type webSignInState int

const (
	webSignInPending webSignInState = iota
	webSignInApproved
	webSignInDenied
)

type webSignIn struct {
	secretHash string // SHA-256 of the browser's request_id
	code       string
	key        string // client address key of the browser
	ip         string // shown to the person approving; "" when unknown
	browser    string
	device     string // device_name the browser sent
	created    time.Time
	expires    time.Time
	state      webSignInState
	userID     string // the approving account
	approver   string // the approving app's device
}

type webSignInStore struct {
	mu       sync.Mutex
	bySecret map[string]*webSignIn
	byCode   map[string]*webSignIn
	order    []*webSignIn // oldest first
	now      func() time.Time
}

func newWebSignInStore(now func() time.Time) *webSignInStore {
	if now == nil {
		now = time.Now
	}
	return &webSignInStore{bySecret: map[string]*webSignIn{}, byCode: map[string]*webSignIn{}, now: now}
}

func secretHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return string(sum[:])
}

func (st *webSignInStore) dropLocked(q *webSignIn) {
	delete(st.bySecret, q.secretHash)
	if st.byCode[q.code] == q {
		delete(st.byCode, q.code)
	}
	for i, o := range st.order {
		if o == q {
			st.order = append(st.order[:i], st.order[i+1:]...)
			break
		}
	}
}

func (st *webSignInStore) pruneLocked(now time.Time) {
	keep := st.order[:0]
	for _, q := range st.order {
		if now.Before(q.expires) {
			keep = append(keep, q)
			continue
		}
		delete(st.bySecret, q.secretHash)
		if st.byCode[q.code] == q {
			delete(st.byCode, q.code)
		}
	}
	st.order = keep
}

func randomDigits(n int) (string, error) {
	var b strings.Builder
	for range n {
		d, err := rand.Int(rand.Reader, big.NewInt(10))
		if err != nil {
			return "", err
		}
		b.WriteByte(byte('0' + d.Int64()))
	}
	return b.String(), nil
}

// start registers a request and returns the browser's secret and the code.
func (st *webSignInStore) start(key, ip, browser, device string) (secret string, q *webSignIn, err error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", nil, err
	}
	secret = base64.RawURLEncoding.EncodeToString(raw[:])
	st.mu.Lock()
	defer st.mu.Unlock()
	now := st.now()
	st.pruneLocked(now)
	var mine []*webSignIn
	for _, o := range st.order {
		if o.key == key {
			mine = append(mine, o)
		}
	}
	for len(mine) >= webSignInsPerKey {
		st.dropLocked(mine[0])
		mine = mine[1:]
	}
	for len(st.order) >= webSignInsTotal {
		st.dropLocked(st.order[0])
	}
	var code string
	for range 20 {
		c, err := randomDigits(webSignInCodeLen)
		if err != nil {
			return "", nil, err
		}
		if st.byCode[c] == nil {
			code = c
			break
		}
	}
	if code == "" {
		return "", nil, errors.New("web sign-in: no free code")
	}
	q = &webSignIn{secretHash: secretHash(secret), code: code, key: key, ip: ip, browser: browser, device: device,
		created: now, expires: now.Add(webSignInTTL)}
	st.bySecret[q.secretHash] = q
	st.byCode[code] = q
	st.order = append(st.order, q)
	return secret, q, nil
}

// waiting is the request with this code while it waits for the app.
func (st *webSignInStore) waiting(code string) (webSignIn, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.pruneLocked(st.now())
	q := st.byCode[code]
	if q == nil || q.state != webSignInPending {
		return webSignIn{}, false
	}
	return *q, true
}

// decide approves (userID != "") or denies the waiting request with code.
func (st *webSignInStore) decide(code string, approve bool, userID, device string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.pruneLocked(st.now())
	q := st.byCode[code]
	if q == nil || q.state != webSignInPending {
		return false
	}
	// The code is used up either way; the browser learns the result.
	delete(st.byCode, code)
	if approve {
		q.state, q.userID, q.approver = webSignInApproved, userID, device
	} else {
		q.state = webSignInDenied
	}
	return true
}

// poll answers the browser holding secret: the request as it is, and
// removes a decided one (a session is made once).
func (st *webSignInStore) poll(secret string) (webSignIn, bool) {
	if secret == "" || len(secret) > 128 {
		return webSignIn{}, false
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	st.pruneLocked(st.now())
	q := st.bySecret[secretHash(secret)]
	if q == nil {
		return webSignIn{}, false
	}
	if q.state != webSignInPending {
		st.dropLocked(q)
	}
	return *q, true
}

// browserLabel names the browser and system of a User-Agent for the
// person approving ("Chrome · Windows"); "" when neither is known.
func browserLabel(ua string) string {
	var name string
	switch {
	case strings.Contains(ua, "SamsungBrowser/"):
		name = "Samsung Internet"
	case strings.Contains(ua, "Edg/"):
		name = "Edge"
	case strings.Contains(ua, "Whale/"):
		name = "Whale"
	case strings.Contains(ua, "Firefox/"), strings.Contains(ua, "FxiOS/"):
		name = "Firefox"
	case strings.Contains(ua, "Chrome/"), strings.Contains(ua, "CriOS/"):
		name = "Chrome"
	case strings.Contains(ua, "Safari/"):
		name = "Safari"
	}
	var sys string
	switch {
	case strings.Contains(ua, "iPhone"), strings.Contains(ua, "iPad"):
		sys = "iOS"
	case strings.Contains(ua, "Android"):
		sys = "Android"
	case strings.Contains(ua, "Mac OS X"), strings.Contains(ua, "Macintosh"):
		sys = "Mac"
	case strings.Contains(ua, "Windows"):
		sys = "Windows"
	case strings.Contains(ua, "Linux"):
		sys = "Linux"
	}
	switch {
	case name != "" && sys != "":
		return name + " · " + sys
	case name != "":
		return name
	default:
		return sys
	}
}

func (s *Server) startWebSignIn(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	var req struct {
		DeviceName string `json:"device_name"`
		Platform   string `json:"platform"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	// The dashboard is served at home only.
	if RouteFrom(r.Context()).Remote() {
		errorReply(w, 403, "not_available_via_relay")
		return
	}
	if req.Platform != session.PlatformWeb {
		errorReply(w, 400, "invalid_device")
		return
	}
	if err := session.ValidateDevice(req.DeviceName, req.Platform); err != nil {
		errorReply(w, 400, "invalid_device")
		return
	}
	ip := clientIP(r)
	shown := ip
	if s.container {
		// Docker: everybody at home arrives as the forwarding container.
		// Its address would only mislead the person approving (M129).
		shown = ""
	}
	secret, q, err := s.auth.webSignIns.start(rateKey(ip), shown, browserLabel(r.UserAgent()), req.DeviceName)
	if err != nil {
		internalError(w, "web sign-in", err)
		return
	}
	jsonReply(w, 201, map[string]any{"request_id": secret, "code": q.code, "expires_at": ts(q.expires),
		"poll_seconds": webSignInPoll})
}

func (s *Server) pollWebSignIn(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	var req struct {
		RequestID string `json:"request_id"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if RouteFrom(r.Context()).Remote() {
		errorReply(w, 403, "not_available_via_relay")
		return
	}
	q, ok := s.auth.webSignIns.poll(req.RequestID)
	switch {
	case !ok:
		jsonReply(w, 200, map[string]any{"status": "expired"})
		return
	case q.state == webSignInPending:
		jsonReply(w, 200, map[string]any{"status": "pending", "expires_at": ts(q.expires)})
		return
	case q.state == webSignInDenied:
		jsonReply(w, 200, map[string]any{"status": "denied"})
		return
	}
	t, id, err := s.auth.Sessions.SignInApproved(r.Context(), q.userID, q.approver,
		session.LoginRequest{DeviceName: q.device, Platform: session.PlatformWeb, Client: client(r)})
	switch {
	case err == nil:
		body := s.tokenBody(w, r, t, id)
		body["status"] = "approved"
		jsonReply(w, 200, body)
	case errors.Is(err, session.ErrInvalidCredentials):
		jsonReply(w, 200, map[string]any{"status": "denied"})
	case errors.Is(err, password.ErrBusy):
		busy(w)
	default:
		internalError(w, "web sign-in", err)
	}
}

// approverOK: only an app session that may act fully approves; a browser
// cannot approve another browser, and a session opened with a temporary
// password may only set a new password.
func approverOK(w http.ResponseWriter, id session.Identity) bool {
	if id.IsBrowser() || id.Platform == session.PlatformWeb {
		errorReply(w, 403, "app_session_required")
		return false
	}
	return true
}

func webSignInKey(userID string) string { return "web-sign-in:" + userID }

// webSignInCode reads {"code"} and finds its waiting request, counting a
// wrong code against the account (it can only sign a browser in to the
// caller's own account, but guessing is still bounded).
func (s *Server) webSignInCode(w http.ResponseWriter, r *http.Request) (session.Identity, string, webSignIn, bool) {
	noStore(w)
	id, _ := IdentityFrom(r.Context())
	var req struct {
		Code string `json:"code"`
	}
	if !decodeJSON(w, r, &req) {
		return id, "", webSignIn{}, false
	}
	if !approverOK(w, id) {
		return id, "", webSignIn{}, false
	}
	code := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		if r == ' ' || r == '-' {
			return -1
		}
		return 'x'
	}, req.Code)
	c, sc := client(r), rateScope(r)
	key := webSignInKey(id.UserID)
	if ok, wait := s.auth.Limiter.AllowIn(sc, rateKey(c.IP), key); !ok {
		rateLimited(w, wait)
		return id, "", webSignIn{}, false
	}
	q, ok := webSignIn{}, false
	if len(code) == webSignInCodeLen && !strings.Contains(code, "x") {
		q, ok = s.auth.webSignIns.waiting(code)
	}
	if !ok {
		s.auth.Limiter.FailureIn(sc, rateKey(c.IP), key)
		errorReply(w, 404, "code_not_found")
		return id, "", webSignIn{}, false
	}
	return id, code, q, true
}

func (s *Server) lookupWebSignIn(w http.ResponseWriter, r *http.Request) {
	_, code, q, ok := s.webSignInCode(w, r)
	if !ok {
		return
	}
	jsonReply(w, 200, map[string]any{"code": code, "browser": q.browser, "ip": q.ip,
		"created_at": ts(q.created), "expires_at": ts(q.expires)})
}

func (s *Server) approveWebSignIn(w http.ResponseWriter, r *http.Request) {
	id, code, _, ok := s.webSignInCode(w, r)
	if !ok {
		return
	}
	if !s.auth.webSignIns.decide(code, true, id.UserID, id.DeviceID) {
		errorReply(w, 404, "code_not_found")
		return
	}
	s.auth.Limiter.Success(rateKey(client(r).IP), webSignInKey(id.UserID))
	w.WriteHeader(204)
}

func (s *Server) denyWebSignIn(w http.ResponseWriter, r *http.Request) {
	_, code, _, ok := s.webSignInCode(w, r)
	if !ok {
		return
	}
	if !s.auth.webSignIns.decide(code, false, "", "") {
		errorReply(w, 404, "code_not_found")
		return
	}
	w.WriteHeader(204)
}
