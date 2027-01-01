// Package engine is the shared core of FileBridge: device identity, discovery,
// pairing, encrypted transfers, file browsing and the storage scanner.
package engine

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"log"
	"math/big"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

const Version = "1.1.0"

// Options configure an engine. Zero values pick sensible defaults.
type Options struct {
	DataDir  string
	SaveDir  string
	Name     string
	Platform string // "windows", "android", "linux"
	Port     int    // TCP port for other devices; falls back to a random one
	UDPPort  int
	Token    string // secret the local UI must present
	Roots    []Root // storage roots supplied by the host (Android)
	Hooks    Hooks
}

// Hooks let the host shell react to engine events. All may be nil.
type Hooks struct {
	FileSaved func(path string)
	Notify    func(title, text string)
	Busy      func(busy bool)
	PickFiles func(folder bool) ([]string, error)
	Open      func(path string) error
	Reveal    func(path string) error
	Frame     func(dark bool) // match the window frame to the interface
}

type Trusted struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Platform string `json:"platform"`
	Addr     string `json:"addr"`
}

type config struct {
	Name       string             `json:"name"`
	SaveDir    string             `json:"saveDir"`
	AutoAccept bool               `json:"autoAccept"`
	Theme      string             `json:"theme,omitempty"` // "light", "dark", or "" to follow the system
	Still      bool               `json:"still,omitempty"` // no moving background
	Trusted    map[string]Trusted `json:"trusted"`
}

type Engine struct {
	opt  Options
	cert tls.Certificate
	id   string // hex sha256 of our certificate
	port int

	mu        sync.Mutex
	cfg       config
	peers     map[string]*peer
	pairing   *pairing
	transfers []*transfer
	nets      []netAddr
	shared    []string
	scans     map[string]*scan
	apps      *AppUsage
	busy      bool

	subsMu sync.Mutex
	subs   map[chan struct{}]bool
	lastUI time.Time

	lib libraryCache
}

func New(opt Options) (*Engine, error) {
	if opt.UDPPort == 0 {
		opt.UDPPort = 47810
	}
	if opt.Port == 0 {
		opt.Port = 47811
	}
	if err := os.MkdirAll(opt.DataDir, 0o700); err != nil {
		return nil, err
	}
	e := &Engine{
		opt:   opt,
		peers: map[string]*peer{},
		scans: map[string]*scan{},
		subs:  map[chan struct{}]bool{},
	}
	if err := e.loadIdentity(); err != nil {
		return nil, err
	}
	e.cfg = config{Name: opt.Name, SaveDir: opt.SaveDir, Trusted: map[string]Trusted{}}
	if b, err := os.ReadFile(e.cfgPath()); err == nil {
		if err := json.Unmarshal(b, &e.cfg); err != nil {
			log.Printf("settings unreadable, starting fresh: %v", err)
		}
	}
	if e.cfg.Trusted == nil {
		e.cfg.Trusted = map[string]Trusted{}
	}
	if e.cfg.Name == "" {
		e.cfg.Name = "My device"
	}
	for id, t := range e.cfg.Trusted {
		e.peers[id] = &peer{ID: id, Name: t.Name, Platform: t.Platform, Addr: t.Addr}
	}
	// Leftovers of a run that was interrupted.
	os.RemoveAll(e.stagingDir())
	os.RemoveAll(e.incomingDir())
	return e, nil
}

func (e *Engine) cfgPath() string     { return filepath.Join(e.opt.DataDir, "settings.json") }
func (e *Engine) stagingDir() string  { return filepath.Join(e.opt.DataDir, "staging") }
func (e *Engine) incomingDir() string { return filepath.Join(e.cfg.SaveDir, ".filebridge-incoming") }

// saveCfg must be called with e.mu held.
func (e *Engine) saveCfg() {
	b, _ := json.MarshalIndent(e.cfg, "", "  ")
	tmp := e.cfgPath() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err == nil {
		err = os.Rename(tmp, e.cfgPath())
		if err != nil {
			log.Printf("save settings: %v", err)
		}
	}
}

func (e *Engine) loadIdentity() error {
	path := filepath.Join(e.opt.DataDir, "identity.pem")
	if b, err := os.ReadFile(path); err == nil {
		if c, err := tls.X509KeyPair(b, b); err == nil {
			e.cert = c
			e.id = fingerprint(c.Certificate[0])
			return nil
		}
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	serial, _ := rand.Int(rand.Reader, big.NewInt(1<<62))
	tpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "FileBridge"},
		NotBefore:    time.Now().Add(-48 * time.Hour),
		NotAfter:     time.Now().AddDate(50, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		return err
	}
	kb, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	out := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	out = append(out, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kb})...)
	if err := os.WriteFile(path, out, 0o600); err != nil {
		return err
	}
	c, err := tls.X509KeyPair(out, out)
	if err != nil {
		return err
	}
	e.cert, e.id = c, fingerprint(der)
	return nil
}

func fingerprint(der []byte) string {
	s := sha256.Sum256(der)
	return hex.EncodeToString(s[:])
}

func randomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// Start opens the network listeners and begins looking for devices.
func (e *Engine) Start() error {
	if err := e.startPeerServer(); err != nil {
		return err
	}
	go e.discoveryLoop()
	go e.housekeeping()
	return nil
}

func (e *Engine) housekeeping() {
	for range time.Tick(4 * time.Second) {
		e.probeTrusted()
		e.expireIdle()
		e.changed()
	}
}

// ---- state pushed to the UI ----

type SelfState struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Platform   string   `json:"platform"`
	Addrs      []string `json:"addrs"`
	SaveDir    string   `json:"saveDir"`
	AutoAccept bool     `json:"autoAccept"`
	Theme      string   `json:"theme"`
	Still      bool     `json:"still"`
	Version    string   `json:"version"`
	CanPick    bool     `json:"canPick"`
}

type PeerState struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Platform string `json:"platform"`
	Addr     string `json:"addr"`
	Online   bool   `json:"online"`
	Trusted  bool   `json:"trusted"`
}

type State struct {
	Self      SelfState             `json:"self"`
	Peers     []PeerState           `json:"peers"`
	Pairing   *PairingState         `json:"pairing"`
	Transfers []TransferState       `json:"transfers"`
	Scans     map[string]ScanStatus `json:"scans"`
	Shared    []string              `json:"shared"`
}

func (e *Engine) Snapshot() State {
	addrs := e.localAddrs()
	e.mu.Lock()
	defer e.mu.Unlock()
	s := State{
		Self: SelfState{e.id, e.cfg.Name, e.opt.Platform, nil, e.cfg.SaveDir, e.cfg.AutoAccept, e.cfg.Theme, e.cfg.Still,
			Version, e.opt.Hooks.PickFiles != nil},
		Peers: []PeerState{}, Transfers: []TransferState{}, Scans: map[string]ScanStatus{},
		Shared: append([]string{}, e.shared...),
	}
	for _, a := range addrs {
		s.Self.Addrs = append(s.Self.Addrs, fmt.Sprintf("%s:%d", a.IP, e.port))
	}
	for id, p := range e.peers {
		_, trusted := e.cfg.Trusted[id]
		if !trusted && !p.online() {
			continue
		}
		s.Peers = append(s.Peers, PeerState{id, p.Name, p.Platform, p.Addr, p.online(), trusted})
	}
	sort.Slice(s.Peers, func(i, j int) bool {
		a, b := s.Peers[i], s.Peers[j]
		if a.Trusted != b.Trusted {
			return a.Trusted
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.ID < b.ID
	})
	if e.pairing != nil {
		s.Pairing = e.pairing.state()
	}
	for i := len(e.transfers) - 1; i >= 0; i-- {
		s.Transfers = append(s.Transfers, e.transfers[i].state())
	}
	for k, sc := range e.scans {
		s.Scans[k] = sc.status()
	}
	return s
}

func (e *Engine) changed() {
	e.subsMu.Lock()
	defer e.subsMu.Unlock()
	for c := range e.subs {
		select {
		case c <- struct{}{}:
		default:
		}
	}
}

func (e *Engine) notify(title, text string) {
	if e.opt.Hooks.Notify != nil {
		e.opt.Hooks.Notify(title, text)
	}
}

// Busy reports whether a transfer is running or waiting for an answer.
func (e *Engine) Busy() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, t := range e.transfers {
		if t.live() {
			return true
		}
	}
	return false
}

// UIAttached reports whether an interface is, or very recently was, connected.
func (e *Engine) UIAttached(grace time.Duration) bool {
	e.subsMu.Lock()
	defer e.subsMu.Unlock()
	return len(e.subs) > 0 || time.Since(e.lastUI) < grace
}

func (e *Engine) updateBusy() {
	b := e.Busy()
	e.mu.Lock()
	flip := b != e.busy
	e.busy = b
	e.mu.Unlock()
	if flip && e.opt.Hooks.Busy != nil {
		e.opt.Hooks.Busy(b)
	}
	e.changed()
}
