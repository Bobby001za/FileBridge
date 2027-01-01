package engine

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// ---- server side: what other devices can call ----

type peerHandler func(w http.ResponseWriter, r *http.Request, from string)

func (e *Engine) startPeerServer() error {
	l, err := net.Listen("tcp4", ":"+strconv.Itoa(e.opt.Port))
	if err != nil {
		if l, err = net.Listen("tcp4", ":0"); err != nil {
			return err
		}
	}
	e.port = l.Addr().(*net.TCPAddr).Port

	mux := http.NewServeMux()
	open := func(pat string, h peerHandler) {
		mux.HandleFunc(pat, func(w http.ResponseWriter, r *http.Request) {
			r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
			h(w, r, fingerprint(r.TLS.PeerCertificates[0].Raw))
		})
	}
	trusted := func(pat string, h peerHandler) {
		mux.HandleFunc(pat, func(w http.ResponseWriter, r *http.Request) {
			id := fingerprint(r.TLS.PeerCertificates[0].Raw)
			if !e.isTrusted(id) {
				http.Error(w, "not paired", http.StatusForbidden)
				return
			}
			h(w, r, id)
		})
	}
	open("GET /p/hello", e.pHello)
	open("POST /p/pair/start", e.pPairStart)
	open("POST /p/pair/reveal", e.pPairReveal)
	open("POST /p/pair/confirm", e.pPairConfirm)
	open("GET /p/pair/status", e.pPairStatus)
	trusted("POST /p/offer", e.pOffer)
	trusted("GET /p/offer/{id}", e.pOfferStatus)
	trusted("POST /p/cancel/{id}", e.pCancel)
	trusted("PUT /p/file/{id}/{idx}", e.pPut)
	trusted("GET /p/file/{id}/{idx}", e.pFileStatus)
	trusted("POST /p/file/{id}/{idx}/done", e.pFileDone)
	trusted("POST /p/file/{id}/{idx}/skip", e.pFileSkip)

	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       90 * time.Second,
		ErrorLog:          log.New(io.Discard, "", 0),
	}
	go srv.Serve(tls.NewListener(l, &tls.Config{
		Certificates: []tls.Certificate{e.cert},
		ClientAuth:   tls.RequireAnyClientCert, // identity = fingerprint, checked per request
		MinVersion:   tls.VersionTLS13,
	}))
	return nil
}

func (e *Engine) isTrusted(id string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	_, ok := e.cfg.Trusted[id]
	return ok
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

// ---- client side ----

// stallConn fails a write that makes no progress, so a phone that left the
// Wi-Fi is noticed instead of hanging the transfer.
type stallConn struct{ net.Conn }

func (c stallConn) Write(b []byte) (int, error) {
	c.Conn.SetWriteDeadline(time.Now().Add(20 * time.Second))
	return c.Conn.Write(b)
}

// client returns an HTTP client that only talks to the device with fingerprint id.
// With an empty id any device is accepted and its fingerprint is stored in *got.
func (e *Engine) client(id string, got *string) *http.Client {
	d := net.Dialer{Timeout: 5 * time.Second, KeepAlive: 10 * time.Second}
	return &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, n, a string) (net.Conn, error) {
			c, err := d.DialContext(ctx, "tcp4", a)
			if err != nil {
				return nil, err
			}
			return stallConn{c}, nil
		},
		TLSHandshakeTimeout:   8 * time.Second,
		ResponseHeaderTimeout: 45 * time.Second,
		IdleConnTimeout:       60 * time.Second,
		WriteBufferSize:       256 << 10,
		TLSClientConfig: &tls.Config{
			Certificates:       []tls.Certificate{e.cert},
			MinVersion:         tls.VersionTLS13,
			InsecureSkipVerify: true, // self-signed by design; pinned just below
			VerifyConnection: func(cs tls.ConnectionState) error {
				fp := fingerprint(cs.PeerCertificates[0].Raw)
				if id != "" && fp != id {
					return errors.New("a different device answered at this address")
				}
				if got != nil {
					*got = fp
				}
				return nil
			},
		},
	}}
}

type httpError struct {
	code int
	msg  string
}

func (h *httpError) Error() string { return h.msg }

func call(ctx context.Context, c *http.Client, method, url string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return err
	}
	res, err := c.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 500))
		return &httpError{res.StatusCode, strings.TrimSpace(string(b))}
	}
	if out == nil {
		io.Copy(io.Discard, io.LimitReader(res.Body, 1<<20))
		return nil
	}
	return json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(out)
}

// friendly turns a network error into something a person can act on.
func friendly(err error, name string) string {
	var ne net.Error
	s := err.Error()
	switch {
	case strings.Contains(s, "different device"):
		return "A different device answered at that address."
	case errors.As(err, &ne) && ne.Timeout(), strings.Contains(s, "refused"), strings.Contains(s, "no route"), strings.Contains(s, "unreachable"):
		return fmt.Sprintf("Can't reach %s. Check that both devices are on the same Wi-Fi, Space Bridge Link is open there, and the PC's firewall allows Space Bridge Link on private networks.", name)
	}
	var he *httpError
	if errors.As(err, &he) && he.code == 403 {
		return name + " no longer recognises this device. Remove it and pair again."
	}
	return "The connection to " + name + " was lost."
}

type helloMsg struct {
	Name     string `json:"name"`
	Platform string `json:"platform"`
	Port     int    `json:"port"`
}

func (e *Engine) me() helloMsg {
	e.mu.Lock()
	defer e.mu.Unlock()
	return helloMsg{e.cfg.Name, e.opt.Platform, e.port}
}

func (e *Engine) pHello(w http.ResponseWriter, r *http.Request, from string) { writeJSON(w, e.me()) }

// hello contacts an address and records who answered. want may be empty.
func (e *Engine) hello(addr, want string) (string, error) {
	var got string
	c := e.client(want, &got)
	defer c.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(context.Background(), 7*time.Second)
	defer cancel()
	var h helloMsg
	if err := call(ctx, c, "GET", "https://"+addr+"/p/hello", nil, &h); err != nil {
		return "", err
	}
	if got == e.id {
		return "", errors.New("that is this device's own address")
	}
	e.sawPeer(got, h.Name, h.Platform, addr)
	return got, nil
}

// Connect finds a device by typed address, for networks where discovery is blocked.
func (e *Engine) Connect(addr string) (string, error) {
	addr = strings.TrimSpace(addr)
	if !strings.Contains(addr, ":") {
		addr += ":47811"
	}
	if h, p, err := net.SplitHostPort(addr); err != nil || net.ParseIP(h) == nil || p == "" {
		return "", errors.New("Enter an address like 192.168.1.20:47811")
	}
	id, err := e.hello(addr, "")
	if err != nil {
		if strings.Contains(err.Error(), "own address") {
			return "", errors.New("That is this device's own address. Enter the one shown on the other device.")
		}
		return "", errors.New(friendly(err, addr))
	}
	return id, nil
}

// ---- pairing ----
//
// Both devices show a six digit code derived from both certificates and a random
// number from each side. The initiator commits to its number before seeing the
// other one, so somebody in the middle gets a single one-in-a-million guess.

type pairing struct {
	peerID, name, platform, addr string
	initiator                    bool
	nonceA, nonceB, commit       string
	code                         string
	localOK, remoteOK            bool
	status                       string // connecting, compare, waiting, done, failed
	err                          string
	created                      time.Time
	answer                       chan bool
}

type PairingState struct {
	PeerID   string `json:"peerId"`
	Name     string `json:"name"`
	Platform string `json:"platform"`
	Code     string `json:"code"`
	Status   string `json:"status"`
	Error    string `json:"error"`
	Incoming bool   `json:"incoming"`
}

func (p *pairing) state() *PairingState {
	return &PairingState{p.peerID, p.name, p.platform, p.code, p.status, p.err, !p.initiator}
}

func (p *pairing) open() bool {
	return (p.status == "connecting" || p.status == "compare" || p.status == "waiting") &&
		time.Since(p.created) < 2*time.Minute
}

func pairCode(a, b, na, nb string) string {
	s := sha256.Sum256([]byte("filebridge-pair|" + a + "|" + b + "|" + na + "|" + nb))
	return fmt.Sprintf("%06d", binary.BigEndian.Uint64(s[:8])%1000000)
}

func hashHex(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

type pairMsg struct {
	helloMsg
	Commit string `json:"commit,omitempty"`
	Nonce  string `json:"nonce,omitempty"`
	OK     bool   `json:"ok,omitempty"`
	Failed bool   `json:"failed,omitempty"`
}

var errBusyPairing = errors.New("another pairing is already in progress")

// Pair starts pairing with a device that was discovered or connected to.
func (e *Engine) Pair(id string) error {
	e.mu.Lock()
	p := e.peers[id]
	if p == nil {
		e.mu.Unlock()
		return errors.New("That device is no longer visible.")
	}
	if e.pairing != nil && e.pairing.open() {
		e.mu.Unlock()
		return errBusyPairing
	}
	pr := &pairing{peerID: id, name: p.Name, platform: p.Platform, addr: p.Addr, initiator: true,
		nonceA: randomHex(32), status: "connecting", created: time.Now(), answer: make(chan bool, 1)}
	e.pairing = pr
	e.mu.Unlock()
	e.changed()
	go e.runPairing(pr)
	return nil
}

func (e *Engine) pairFail(pr *pairing, msg string) {
	e.mu.Lock()
	if pr.status != "done" {
		pr.status, pr.err = "failed", msg
	}
	e.mu.Unlock()
	e.changed()
}

func (e *Engine) runPairing(pr *pairing) {
	c := e.client(pr.peerID, nil)
	defer c.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	base := "https://" + pr.addr
	var r pairMsg
	if err := call(ctx, c, "POST", base+"/p/pair/start", pairMsg{helloMsg: e.me(), Commit: hashHex(pr.nonceA)}, &r); err != nil {
		var he *httpError
		if errors.As(err, &he) && he.code == 409 {
			e.pairFail(pr, pr.name+" is busy pairing with another device. Try again in a moment.")
		} else {
			e.pairFail(pr, friendly(err, pr.name))
		}
		return
	}
	if len(r.Nonce) != 64 {
		e.pairFail(pr, "The other device sent an unexpected answer.")
		return
	}
	if err := call(ctx, c, "POST", base+"/p/pair/reveal", pairMsg{Nonce: pr.nonceA}, nil); err != nil {
		e.pairFail(pr, friendly(err, pr.name))
		return
	}
	e.mu.Lock()
	pr.nonceB = r.Nonce
	pr.code = pairCode(e.id, pr.peerID, pr.nonceA, pr.nonceB)
	if pr.status == "connecting" {
		pr.status = "compare"
	}
	e.mu.Unlock()
	e.changed()

	tick := time.NewTicker(600 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			e.pairFail(pr, "Pairing timed out.")
			return
		case ok := <-pr.answer:
			err := call(ctx, c, "POST", base+"/p/pair/confirm", pairMsg{OK: ok}, nil)
			if !ok {
				return // already marked as failed locally
			}
			if err != nil {
				e.pairFail(pr, friendly(err, pr.name))
				return
			}
			e.mu.Lock()
			pr.localOK = true
			e.mu.Unlock()
		case <-tick.C:
			var s pairMsg
			if err := call(ctx, c, "GET", base+"/p/pair/status", nil, &s); err != nil {
				continue
			}
			if s.Failed {
				e.pairFail(pr, pr.name+" cancelled the pairing.")
				return
			}
			e.mu.Lock()
			pr.remoteOK = s.OK
			e.mu.Unlock()
		}
		if e.finishPairing(pr) {
			return
		}
	}
}

// finishPairing stores the trust once both people confirmed the code.
func (e *Engine) finishPairing(pr *pairing) bool {
	e.mu.Lock()
	if !pr.localOK || !pr.remoteOK || pr.status == "failed" {
		e.mu.Unlock()
		return false
	}
	pr.status = "done"
	e.cfg.Trusted[pr.peerID] = Trusted{pr.peerID, pr.name, pr.platform, pr.addr}
	e.saveCfg()
	e.mu.Unlock()
	e.sawPeer(pr.peerID, pr.name, pr.platform, pr.addr)
	e.changed()
	return true
}

// AnswerPairing is the person's verdict on whether the codes match.
func (e *Engine) AnswerPairing(ok bool) {
	e.mu.Lock()
	pr := e.pairing
	if pr == nil {
		e.mu.Unlock()
		return
	}
	if !pr.open() {
		e.pairing = nil // dismiss a finished dialog
		e.mu.Unlock()
		e.changed()
		return
	}
	if ok && pr.status != "compare" {
		e.mu.Unlock()
		return
	}
	if ok {
		pr.status = "waiting"
		if !pr.initiator {
			pr.localOK = true
		}
	} else {
		pr.status, pr.err = "failed", "Pairing cancelled. Nothing was shared."
	}
	e.mu.Unlock()
	if pr.initiator {
		pr.answer <- ok
	} else {
		e.finishPairing(pr)
	}
	e.changed()
}

func (e *Engine) pPairStart(w http.ResponseWriter, r *http.Request, from string) {
	var m pairMsg
	if json.NewDecoder(r.Body).Decode(&m) != nil || len(m.Commit) != 64 || m.Port < 1 || m.Port > 65535 {
		http.Error(w, "bad request", 400)
		return
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	addr := net.JoinHostPort(host, strconv.Itoa(m.Port))
	e.mu.Lock()
	if e.pairing != nil && e.pairing.open() && e.pairing.peerID != from {
		e.mu.Unlock()
		http.Error(w, errBusyPairing.Error(), 409)
		return
	}
	if p := e.pairing; p != nil && p.open() && p.initiator && e.id < from {
		// Both pressed Pair at once: the lower identity stays the initiator.
		e.mu.Unlock()
		http.Error(w, errBusyPairing.Error(), 409)
		return
	}
	pr := &pairing{peerID: from, name: clip(m.Name, 60), platform: clip(m.Platform, 12), addr: addr,
		commit: m.Commit, nonceB: randomHex(32), status: "connecting", created: time.Now()}
	e.pairing = pr
	e.mu.Unlock()
	e.sawPeer(from, m.Name, m.Platform, addr)
	writeJSON(w, pairMsg{helloMsg: e.me(), Nonce: pr.nonceB})
}

// incomingPairing returns the current pairing if it was started by from.
func (e *Engine) incomingPairing(from string) *pairing {
	if p := e.pairing; p != nil && !p.initiator && p.peerID == from {
		return p
	}
	return nil
}

func (e *Engine) pPairReveal(w http.ResponseWriter, r *http.Request, from string) {
	var m pairMsg
	json.NewDecoder(r.Body).Decode(&m)
	e.mu.Lock()
	pr := e.incomingPairing(from)
	if pr == nil || pr.status != "connecting" || hashHex(m.Nonce) != pr.commit {
		e.mu.Unlock()
		http.Error(w, "pairing check failed", 400)
		return
	}
	pr.code = pairCode(from, e.id, m.Nonce, pr.nonceB)
	pr.status = "compare"
	name := pr.name
	e.mu.Unlock()
	e.changed()
	e.notify("Pair with "+name+"?", "Open Space Bridge Link and compare the code on both screens.")
	writeJSON(w, struct{}{})
}

func (e *Engine) pPairConfirm(w http.ResponseWriter, r *http.Request, from string) {
	var m pairMsg
	json.NewDecoder(r.Body).Decode(&m)
	e.mu.Lock()
	pr := e.incomingPairing(from)
	if pr == nil || !pr.open() || pr.code == "" {
		e.mu.Unlock()
		http.Error(w, "no pairing in progress", 400)
		return
	}
	if m.OK {
		pr.remoteOK = true
	}
	e.mu.Unlock()
	if m.OK {
		e.finishPairing(pr)
	} else {
		e.pairFail(pr, pr.name+" cancelled the pairing.")
	}
	writeJSON(w, struct{}{})
}

func (e *Engine) pPairStatus(w http.ResponseWriter, r *http.Request, from string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	pr := e.incomingPairing(from)
	if pr == nil {
		// Dismissed after success counts as confirmed; otherwise it is gone.
		_, ok := e.cfg.Trusted[from]
		writeJSON(w, pairMsg{OK: ok, Failed: !ok})
		return
	}
	writeJSON(w, pairMsg{OK: pr.localOK, Failed: pr.status == "failed"})
}

// Unpair forgets a device; it can no longer send or receive.
func (e *Engine) Unpair(id string) {
	e.mu.Lock()
	delete(e.cfg.Trusted, id)
	e.saveCfg()
	var live []*transfer
	for _, t := range e.transfers {
		if t.peerID == id && t.live() {
			live = append(live, t)
		}
	}
	e.mu.Unlock()
	for _, t := range live {
		e.CancelTransfer(t.id)
	}
	e.changed()
}
