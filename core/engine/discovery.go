package engine

import (
	"encoding/json"
	"log"
	"net"
	"net/netip"
	"sort"
	"strings"
	"time"
)

type peer struct {
	ID, Name, Platform, Addr string
	seen                     time.Time
}

func (p *peer) online() bool { return time.Since(p.seen) < 14*time.Second }

type netAddr struct {
	IP     string `json:"ip"`
	Prefix int    `json:"prefix"`
}

type beacon struct {
	App      string `json:"app"`
	ID       string `json:"id"`
	Name     string `json:"name"`
	Platform string `json:"platform"`
	Port     int    `json:"port"`
	Reply    bool   `json:"reply,omitempty"`
}

// SetNetworks is used on Android, where apps may not enumerate interfaces natively.
func (e *Engine) SetNetworks(n []netAddr) {
	e.mu.Lock()
	e.nets = n
	e.mu.Unlock()
	e.changed()
}

func (e *Engine) localAddrs() []netAddr {
	if e.opt.Platform == "android" {
		e.mu.Lock()
		defer e.mu.Unlock()
		return append([]netAddr(nil), e.nets...)
	}
	type cand struct {
		netAddr
		rank int
	}
	var out []cand
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 {
			continue
		}
		rank := 0
		for _, v := range []string{"vethernet", "wsl", "docker", "virtualbox", "vmware", "hyper-v", "tailscale", "br-"} {
			if strings.Contains(strings.ToLower(i.Name), v) {
				rank = 1
			}
		}
		as, _ := i.Addrs()
		for _, a := range as {
			n, ok := a.(*net.IPNet)
			if !ok || n.IP.To4() == nil || n.IP.IsLinkLocalUnicast() {
				continue
			}
			ones, _ := n.Mask.Size()
			out = append(out, cand{netAddr{n.IP.String(), ones}, rank})
		}
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].rank < out[b].rank })
	res := make([]netAddr, len(out))
	for i, c := range out {
		res[i] = c.netAddr
	}
	return res
}

func broadcastOf(n netAddr) (string, bool) {
	a, err := netip.ParseAddr(n.IP)
	if err != nil || !a.Is4() || n.Prefix < 8 || n.Prefix > 30 {
		return "", false
	}
	b := a.As4()
	for bit := n.Prefix; bit < 32; bit++ {
		b[bit/8] |= 1 << (7 - bit%8)
	}
	return netip.AddrFrom4(b).String(), true
}

func (e *Engine) discoveryLoop() {
	for {
		c, err := net.ListenUDP("udp4", &net.UDPAddr{Port: e.opt.UDPPort})
		if err != nil {
			log.Printf("discovery: %v", err)
			time.Sleep(10 * time.Second)
			continue
		}
		stop := make(chan struct{})
		go func() {
			for {
				e.announce(c)
				select {
				case <-stop:
					return
				case <-time.After(3 * time.Second):
				}
			}
		}()
		buf := make([]byte, 2048)
		fails := 0
		for fails < 20 {
			n, from, err := c.ReadFromUDP(buf)
			if err != nil { // Windows reports ICMP errors here; they are harmless
				fails++
				time.Sleep(50 * time.Millisecond)
				continue
			}
			fails = 0
			e.heard(c, buf[:n], from)
		}
		close(stop)
		c.Close()
	}
}

func (e *Engine) beaconBytes(reply bool) []byte {
	e.mu.Lock()
	defer e.mu.Unlock()
	b, _ := json.Marshal(beacon{"filebridge", e.id, e.cfg.Name, e.opt.Platform, e.port, reply})
	return b
}

func (e *Engine) announce(c *net.UDPConn) {
	msg := e.beaconBytes(false)
	targets := map[string]bool{"255.255.255.255": true}
	for _, n := range e.localAddrs() {
		if b, ok := broadcastOf(n); ok {
			targets[b] = true
		}
	}
	for t := range targets {
		c.WriteToUDP(msg, &net.UDPAddr{IP: net.ParseIP(t), Port: e.opt.UDPPort})
	}
}

func (e *Engine) heard(c *net.UDPConn, b []byte, from *net.UDPAddr) {
	var m beacon
	if json.Unmarshal(b, &m) != nil || m.App != "filebridge" || m.ID == e.id ||
		len(m.ID) != 64 || m.Port < 1 || m.Port > 65535 {
		return
	}
	addr := netip.AddrPortFrom(from.AddrPort().Addr().Unmap(), uint16(m.Port)).String()
	e.sawPeer(m.ID, m.Name, m.Platform, addr)
	if !m.Reply {
		c.WriteToUDP(e.beaconBytes(true), from)
	}
}

func clip(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if r < 32 || r == 0x202e || r == 0x202d {
			return -1
		}
		return r
	}, s)
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// sawPeer records where a device is. The identity claimed here is not trusted:
// every connection checks the certificate fingerprint again.
func (e *Engine) sawPeer(id, name, platform, addr string) {
	name, platform = clip(name, 60), clip(platform, 12)
	e.mu.Lock()
	p := e.peers[id]
	if p == nil {
		if len(e.peers) > 200 {
			for k, v := range e.peers {
				if _, t := e.cfg.Trusted[k]; !t && !v.online() {
					delete(e.peers, k)
				}
			}
			if len(e.peers) > 200 {
				e.mu.Unlock()
				return
			}
		}
		p = &peer{ID: id}
		e.peers[id] = p
	}
	diff := !p.online() || p.Name != name || p.Addr != addr
	p.Name, p.Platform, p.Addr, p.seen = name, platform, addr, time.Now()
	if t, ok := e.cfg.Trusted[id]; ok && (t.Addr != addr || t.Name != name) {
		t.Addr, t.Name = addr, name
		e.cfg.Trusted[id] = t
		e.saveCfg()
	}
	e.mu.Unlock()
	if diff {
		e.changed()
	}
}

// probeTrusted reaches paired devices directly, for networks that drop broadcasts.
func (e *Engine) probeTrusted() {
	e.mu.Lock()
	var try []peer
	for id := range e.cfg.Trusted {
		if p := e.peers[id]; p != nil && p.Addr != "" && time.Since(p.seen) > 8*time.Second {
			try = append(try, *p)
		}
	}
	e.mu.Unlock()
	for _, p := range try {
		go e.hello(p.Addr, p.ID)
	}
}
