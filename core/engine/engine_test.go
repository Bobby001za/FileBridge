package engine

import (
	"bytes"
	"crypto/rand"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"
)

func start(t *testing.T, name string) *Engine {
	t.Helper()
	d := t.TempDir()
	e, err := New(Options{DataDir: d + "/data", SaveDir: d + "/save", Name: name, Platform: "linux", Port: 1, UDPPort: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.startPeerServer(); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *Engine) addr() string { return "127.0.0.1:" + strconv.Itoa(e.port) }

func wait(t *testing.T, what string, f func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if f() {
			return
		}
	}
	t.Fatal("timed out waiting for " + what)
}

func pair(t *testing.T, a, b *Engine, via string) {
	t.Helper()
	id, err := a.Connect(via)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Pair(id); err != nil {
		t.Fatal(err)
	}
	wait(t, "codes", func() bool {
		x, y := a.Snapshot().Pairing, b.Snapshot().Pairing
		return x != nil && y != nil && x.Status == "compare" && y.Status == "compare"
	})
	x, y := a.Snapshot().Pairing, b.Snapshot().Pairing
	if x.Code != y.Code || len(x.Code) != 6 {
		t.Fatalf("codes differ: %q %q", x.Code, y.Code)
	}
	a.AnswerPairing(true)
	time.Sleep(50 * time.Millisecond)
	if a.isTrusted(b.id) || b.isTrusted(a.id) {
		t.Fatal("trusted before both people confirmed")
	}
	b.AnswerPairing(true)
	wait(t, "trust", func() bool { return a.isTrusted(b.id) && b.isTrusted(a.id) })
}

func blob(t *testing.T, p string, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	rand.Read(b)
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return b
}

func same(t *testing.T, p string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(p)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("%s differs (%v, %d vs %d bytes)", p, err, len(got), len(want))
	}
}

func final(e *Engine, id string) string {
	if t := e.findTransfer(id); t != nil && !t.live() {
		return t.state().Status
	}
	return ""
}

func TestPairAndSendBothWays(t *testing.T) {
	a, b := start(t, "PC"), start(t, "Phone")
	pair(t, a, b, b.addr())
	src := t.TempDir()
	one := blob(t, src+"/trip/day 1/clip.mp4", 3<<20+17)
	two := blob(t, src+"/trip/ünï.jpg", 12345)
	blob(t, src+"/trip/empty.txt", 0)
	solo := blob(t, src+"/song.mp3", 999)
	id, err := a.Send(b.id, []string{src + "/trip", src + "/song.mp3"})
	if err != nil {
		t.Fatal(err)
	}
	wait(t, "offer", func() bool { return b.findTransfer(id) != nil })
	if n, _ := os.ReadDir(b.cfg.SaveDir); len(n) != 0 {
		t.Fatal("something was written before the person accepted")
	}
	b.AcceptTransfer(id)
	wait(t, "both done", func() bool { return final(a, id) == stDone && final(b, id) == stDone })
	same(t, b.cfg.SaveDir+"/trip/day 1/clip.mp4", one)
	same(t, b.cfg.SaveDir+"/trip/ünï.jpg", two)
	same(t, b.cfg.SaveDir+"/trip/empty.txt", nil)
	same(t, b.cfg.SaveDir+"/song.mp3", solo)
	if s := b.findTransfer(id).state(); s.Bytes != s.Total || s.DoneFiles != 4 {
		t.Fatalf("receiver counters off: %+v", s)
	}
	wait(t, "temp folder removed", func() bool { _, err := os.Stat(b.incomingDir()); return os.IsNotExist(err) })

	// The other way round, same name again: must not overwrite.
	b.cfg.AutoAccept, a.cfg.AutoAccept = true, true
	blob(t, a.cfg.SaveDir+"/song.mp3", 5)
	id, _ = b.Send(a.id, []string{b.cfg.SaveDir + "/song.mp3"})
	wait(t, "reverse", func() bool { return final(a, id) == stDone && final(b, id) == stDone })
	same(t, a.cfg.SaveDir+"/song (1).mp3", solo)
}

func TestDeclineAndCancel(t *testing.T) {
	a, b := start(t, "PC"), start(t, "Phone")
	pair(t, a, b, b.addr())
	f := t.TempDir() + "/x.bin"
	blob(t, f, 100)
	id, _ := a.Send(b.id, []string{f})
	wait(t, "offer", func() bool { return b.findTransfer(id) != nil })
	b.DeclineTransfer(id)
	wait(t, "declined", func() bool { return final(a, id) == stDeclined })
	id, _ = a.Send(b.id, []string{f})
	wait(t, "offer", func() bool { return b.findTransfer(id) != nil })
	a.CancelTransfer(id)
	wait(t, "cancelled", func() bool { return final(b, id) == stCancelled })
	if n, _ := os.ReadDir(b.cfg.SaveDir); len(n) != 0 {
		t.Fatal("declined transfer left files behind")
	}
}

// A proxy that cuts the connection part-way, like a phone leaving the Wi-Fi.
func flaky(t *testing.T, to string, cutAfter int64, cuts int32) string {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	var used atomic.Int32
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				s, err := net.Dial("tcp4", to)
				if err != nil {
					return
				}
				defer s.Close()
				go func() { io.Copy(c, s); c.Close() }()
				if used.Load() < cuts {
					if n, _ := io.CopyN(s, c, cutAfter); n == cutAfter {
						used.Add(1)
					}
					return
				}
				io.Copy(s, c)
			}()
		}
	}()
	return l.Addr().String()
}

func TestResumeAfterDroppedConnection(t *testing.T) {
	a, b := start(t, "PC"), start(t, "Phone")
	pair(t, a, b, b.addr())
	b.cfg.AutoAccept = true
	a.sawPeer(b.id, "Phone", "android", flaky(t, b.addr(), 4<<20, 3))
	f := t.TempDir() + "/movie.mkv"
	want := blob(t, f, 20<<20)
	id, _ := a.Send(b.id, []string{f})
	wait(t, "finish despite drops", func() bool { return final(a, id) != "" && final(b, id) != "" })
	if final(a, id) != stDone {
		t.Fatalf("sender: %+v", a.findTransfer(id).state())
	}
	same(t, b.cfg.SaveDir+"/movie.mkv", want)
	if s := a.findTransfer(id).state(); s.Bytes != s.Total {
		t.Fatalf("progress drifted: %d of %d", s.Bytes, s.Total)
	}
}

func TestStrangersAreRefused(t *testing.T) {
	a, b := start(t, "Stranger"), start(t, "Phone")
	c := a.client(b.id, nil)
	base := "https://" + b.addr()
	err := call(t.Context(), c, "POST", base+"/p/offer", offer{randomHex(12), []wireFile{{"x", 1, 0}}}, nil)
	if he, ok := err.(*httpError); !ok || he.code != 403 {
		t.Fatalf("unpaired offer got %v", err)
	}
	// Confirming a pairing nobody started must not create trust.
	call(t.Context(), c, "POST", base+"/p/pair/confirm", pairMsg{OK: true}, nil)
	// A wrong reveal must not produce a code.
	call(t.Context(), c, "POST", base+"/p/pair/start", pairMsg{helloMsg: a.me(), Commit: hashHex("one")}, nil)
	if call(t.Context(), c, "POST", base+"/p/pair/reveal", pairMsg{Nonce: "two"}, nil) == nil {
		t.Fatal("reveal accepted with a broken commitment")
	}
	if b.isTrusted(a.id) {
		t.Fatal("trust without consent")
	}
	// Another device at the expected address is noticed.
	x := start(t, "Impostor")
	if _, err := a.hello(x.addr(), b.id); err == nil || !strings.Contains(err.Error(), "different device") {
		t.Fatalf("impostor accepted: %v", err)
	}
}

func TestCleanRel(t *testing.T) {
	for in, want := range map[string]string{
		"../../etc/passwd":       "etc/passwd",
		`..\..\Windows\evil.dll`: "Windows/evil.dll",
		"/abs/file.txt":          "abs/file.txt",
		`C:\x.txt`:               "C_/x.txt",
		"a/./b/../c.txt":         "a/b/c.txt",
		"con.txt":                "_con.txt",
		"trail. ":                "trail",
		"..":                     "unnamed",
		"ok/Ünï (1).jpg":         "ok/Ünï (1).jpg",
		"a\x00b?.png":            "a_b_.png",
	} {
		if got := cleanRel(in); got != want {
			t.Errorf("cleanRel(%q) = %q, want %q", in, got, want)
		}
	}
	if l := cleanRel(strings.Repeat("é", 300) + ".jpg"); len(l) > 200 || !strings.HasSuffix(l, ".jpg") {
		t.Errorf("long name: %d %q", len(l), l)
	}
}

func TestScanAddsUp(t *testing.T) {
	r := t.TempDir()
	blob(t, r+"/DCIM/a.jpg", 2<<20)
	blob(t, r+"/DCIM/deep/b.jpg", 1<<20)
	blob(t, r+"/Movies/c.mp4", 5<<20)
	blob(t, r+"/Android/data/app/x.bin", 1<<20)
	blob(t, r+"/Android/media/com.whatsapp/v.mp4", 3<<20)
	e, _ := New(Options{DataDir: t.TempDir(), SaveDir: t.TempDir(), Platform: "android", Roots: []Root{{Name: "Phone", Path: r}}})
	if err := e.StartScan(r); err != nil {
		t.Fatal(err)
	}
	wait(t, "scan", func() bool { return e.scanFor(r) != nil })
	rep, err := e.Report(r)
	if err != nil {
		t.Fatal(err)
	}
	var sum int64
	got := map[string]int64{}
	for _, c := range rep.Cats {
		sum += c.Size
		got[c.Key] = c.Size
	}
	if sum != rep.Used {
		t.Errorf("categories add to %d, used is %d", sum, rep.Used)
	}
	if got["photos"] != 3<<20 || got["videos"] != 8<<20 || got["other"] != 0 {
		t.Errorf("categories: %v", got)
	}
	f, err := e.Folder(r, "videos")
	if err != nil || len(f.Folders) != 2 || f.Folders[0].Name != "Movies" || f.Biggest[0].Name != "c.mp4" {
		t.Errorf("folder report: %+v %v", f, err)
	}
	if e.StartScan(t.TempDir()) == nil {
		t.Error("scanned a folder that isn't a drive")
	}
}

func TestLocalAPINeedsToken(t *testing.T) {
	e := start(t, "PC")
	url, err := e.ServeUI(fstest.MapFS{"index.html": {Data: []byte("hi")}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	base, _, _ := strings.Cut(url, "/?k=")
	get := func(c *http.Client, u string, h func(*http.Request)) int {
		r, _ := http.NewRequest("GET", u, nil)
		if h != nil {
			h(r)
		}
		res, err := c.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	if c := get(http.DefaultClient, base+"/api/state", nil); c != 403 {
		t.Errorf("no token: %d", c)
	}
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	if s := get(c, url, nil); s != 200 {
		t.Errorf("open: %d", s)
	}
	if s := get(c, base+"/api/state", nil); s != 200 {
		t.Errorf("with cookie: %d", s)
	}
	if s := get(c, base+"/api/state", func(r *http.Request) { r.Host = "evil.example" }); s != 403 {
		t.Errorf("rebinding: %d", s)
	}
	if s := get(c, base+"/api/state", func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }); s != 403 {
		t.Errorf("foreign origin: %d", s)
	}
}
