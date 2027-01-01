package engine

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ServeUI runs the interface on a loopback port and returns the address to open.
// Every request needs the secret token, so other apps and web pages on this
// machine can't drive FileBridge.
func (e *Engine) ServeUI(ui fs.FS, port int) (string, error) {
	l, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		return "", err
	}
	host := l.Addr().String()
	if e.opt.Token == "" {
		e.opt.Token = randomHex(24)
	}
	token := e.opt.Token
	okToken := func(s string) bool { return subtle.ConstantTimeCompare([]byte(s), []byte(token)) == 1 }

	mux := http.NewServeMux()
	e.routes(mux)
	files := http.FileServerFS(ui)
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" && okToken(r.URL.Query().Get("k")) {
			http.SetCookie(w, &http.Cookie{Name: "fb", Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
			self := e.Snapshot().Self // lets the page start in the right colours instead of flashing
			http.SetCookie(w, &http.Cookie{Name: "look", Value: fmt.Sprintf("%s.%t", self.Theme, self.Still), Path: "/", SameSite: http.SameSiteStrictMode})
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; frame-ancestors 'none'")
		files.ServeHTTP(w, r)
	})
	guard := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != host {
			http.Error(w, "wrong host", http.StatusForbidden)
			return
		}
		if o := r.Header.Get("Origin"); o != "" && o != "http://"+host {
			http.Error(w, "wrong origin", http.StatusForbidden)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			c, err := r.Cookie("fb")
			if !(err == nil && okToken(c.Value)) && !okToken(r.Header.Get("X-FileBridge-Token")) {
				http.Error(w, "not allowed", http.StatusForbidden)
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
	go (&http.Server{Handler: guard, ReadHeaderTimeout: 10 * time.Second}).Serve(l)
	return "http://" + host + "/?k=" + token, nil
}

func readBody[T any](r *http.Request) (v T, err error) {
	err = json.NewDecoder(io.LimitReader(r.Body, 32<<20)).Decode(&v)
	return
}

func reply(w http.ResponseWriter, v any, err error) {
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(400)
		json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}
	if v == nil {
		v = struct{}{}
	}
	writeJSON(w, v)
}

func (e *Engine) routes(mux *http.ServeMux) {
	get := func(p string, h func(r *http.Request) (any, error)) {
		mux.HandleFunc("GET /api/"+p, func(w http.ResponseWriter, r *http.Request) { v, err := h(r); reply(w, v, err) })
	}
	post := func(p string, h func(r *http.Request) (any, error)) {
		mux.HandleFunc("POST /api/"+p, func(w http.ResponseWriter, r *http.Request) { v, err := h(r); reply(w, v, err) })
	}
	q := func(r *http.Request, k string) string { return r.URL.Query().Get(k) }

	get("state", func(r *http.Request) (any, error) { return e.Snapshot(), nil })
	mux.HandleFunc("GET /api/events", e.events)

	get("places", func(r *http.Request) (any, error) {
		return map[string]any{"roots": e.Roots(), "places": e.Places()}, nil
	})
	get("browse", func(r *http.Request) (any, error) { return e.Browse(q(r, "path")) })
	get("library", func(r *http.Request) (any, error) {
		off, _ := strconv.Atoi(q(r, "offset"))
		l, n := e.Library(q(r, "kind"), off, 200)
		if l == nil {
			l = []Entry{}
		}
		return map[string]any{"entries": l, "total": n}, nil
	})
	mux.HandleFunc("GET /api/thumb", func(w http.ResponseWriter, r *http.Request) {
		b, err := e.Thumb(q(r, "path"))
		if err != nil {
			http.Error(w, "no preview", 404)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Cache-Control", "private, max-age=86400")
		w.Write(b)
	})

	post("settings", func(r *http.Request) (any, error) {
		m, err := readBody[struct {
			Name       *string `json:"name"`
			SaveDir    *string `json:"saveDir"`
			AutoAccept *bool   `json:"autoAccept"`
			Theme      *string `json:"theme"`
			Still      *bool   `json:"still"`
		}](r)
		if err != nil {
			return nil, err
		}
		if m.SaveDir != nil {
			d := filepath.Clean(strings.TrimSpace(*m.SaveDir))
			if !filepath.IsAbs(d) {
				return nil, errors.New("Enter a full folder path.")
			}
			if err := os.MkdirAll(d, 0o755); err != nil {
				return nil, errors.New("Space Bridge Link can't create or open that folder.")
			}
			m.SaveDir = &d
		}
		if m.SaveDir != nil && e.Busy() {
			return nil, errors.New("Wait for the current transfer to finish before changing the save folder.")
		}
		e.mu.Lock()
		if m.Name != nil {
			if n := strings.TrimSpace(clip(*m.Name, 40)); n != "" {
				e.cfg.Name = n
			}
		}
		if m.SaveDir != nil {
			e.cfg.SaveDir = *m.SaveDir
		}
		if m.AutoAccept != nil {
			e.cfg.AutoAccept = *m.AutoAccept
		}
		if m.Theme != nil && (*m.Theme == "" || *m.Theme == "light" || *m.Theme == "dark") {
			e.cfg.Theme = *m.Theme
		}
		if m.Still != nil {
			e.cfg.Still = *m.Still
		}
		e.saveCfg()
		e.mu.Unlock()
		e.changed()
		return nil, nil
	})

	post("frame", func(r *http.Request) (any, error) {
		m, err := readBody[struct {
			Dark bool `json:"dark"`
		}](r)
		if err == nil && e.opt.Hooks.Frame != nil {
			e.opt.Hooks.Frame(m.Dark)
		}
		return nil, err
	})

	type idMsg struct {
		ID string `json:"id"`
	}
	post("connect", func(r *http.Request) (any, error) {
		m, err := readBody[struct {
			Addr string `json:"addr"`
		}](r)
		if err != nil {
			return nil, err
		}
		id, err := e.Connect(m.Addr)
		return idMsg{id}, err
	})
	post("pair", func(r *http.Request) (any, error) {
		m, err := readBody[idMsg](r)
		if err != nil {
			return nil, err
		}
		return nil, e.Pair(m.ID)
	})
	post("pair/answer", func(r *http.Request) (any, error) {
		m, err := readBody[struct {
			OK bool `json:"ok"`
		}](r)
		if err == nil {
			e.AnswerPairing(m.OK)
		}
		return nil, err
	})
	post("unpair", func(r *http.Request) (any, error) {
		m, err := readBody[idMsg](r)
		if err == nil {
			e.Unpair(m.ID)
		}
		return nil, err
	})
	post("send", func(r *http.Request) (any, error) {
		m, err := readBody[struct {
			To    string   `json:"to"`
			Paths []string `json:"paths"`
		}](r)
		if err != nil {
			return nil, err
		}
		id, err := e.Send(m.To, m.Paths)
		return idMsg{id}, err
	})
	post("transfer/{id}/{act}", func(r *http.Request) (any, error) {
		id := r.PathValue("id")
		switch r.PathValue("act") {
		case "accept":
			e.AcceptTransfer(id)
		case "decline":
			e.DeclineTransfer(id)
		case "cancel":
			e.CancelTransfer(id)
		}
		return nil, nil
	})
	post("history/clear", func(r *http.Request) (any, error) { e.ClearHistory(); return nil, nil })

	post("scan", func(r *http.Request) (any, error) { return nil, e.StartScan(q(r, "root")) })
	get("scan/report", func(r *http.Request) (any, error) { return e.Report(q(r, "root")) })
	get("scan/folder", func(r *http.Request) (any, error) { return e.Folder(q(r, "path"), q(r, "cat")) })

	post("open", func(r *http.Request) (any, error) {
		p := q(r, "path")
		switch strings.ToLower(filepath.Ext(p)) {
		case ".exe", ".msi", ".bat", ".cmd", ".com", ".scr", ".ps1", ".vbs", ".js", ".jse", ".wsf", ".hta", ".lnk", ".reg", ".pif", ".msix", ".jar", ".cpl", ".url":
			return nil, e.reveal(p) // never launch programs; show where they are instead
		}
		if e.opt.Hooks.Open == nil {
			return nil, errors.New("Opening files isn't supported here.")
		}
		return nil, e.opt.Hooks.Open(p)
	})
	post("reveal", func(r *http.Request) (any, error) { return nil, e.reveal(q(r, "path")) })
	post("pick", func(r *http.Request) (any, error) {
		if e.opt.Hooks.PickFiles == nil {
			return nil, errors.New("not supported")
		}
		ps, err := e.opt.Hooks.PickFiles(q(r, "folder") == "1")
		if err != nil {
			return nil, err
		}
		return e.describe(ps), nil
	})
	post("describe", func(r *http.Request) (any, error) {
		ps, err := readBody[[]string](r)
		return e.describe(ps), err
	})

	// Files dragged onto the window arrive as data, not as paths.
	mux.HandleFunc("PUT /api/drop", func(w http.ResponseWriter, r *http.Request) {
		batch := q(r, "batch")
		if !isHex(batch, 16) {
			http.Error(w, "bad batch", 400)
			return
		}
		rel := cleanRel(q(r, "name"))
		dst := filepath.Join(e.stagingDir(), batch, filepath.FromSlash(rel))
		err := os.MkdirAll(filepath.Dir(dst), 0o700)
		if err == nil {
			var f *os.File
			if f, err = os.Create(dst); err == nil {
				_, err = io.Copy(f, r.Body)
				if cerr := f.Close(); err == nil {
					err = cerr
				}
			}
		}
		if err != nil {
			os.Remove(dst)
			reply(w, nil, fmt.Errorf("Couldn't read the dropped file: %w", err))
			return
		}
		top, _, _ := strings.Cut(rel, "/")
		reply(w, map[string]string{"path": filepath.Join(e.stagingDir(), batch, top)}, nil)
	})

	// Used by the Android shell.
	post("shared", func(r *http.Request) (any, error) {
		ps, err := readBody[[]string](r)
		if err == nil {
			e.mu.Lock()
			e.shared = ps
			e.mu.Unlock()
			e.changed()
		}
		return nil, err
	})
	post("net", func(r *http.Request) (any, error) {
		n, err := readBody[[]netAddr](r)
		if err == nil {
			e.SetNetworks(n)
		}
		return nil, err
	})
	post("apps", func(r *http.Request) (any, error) {
		a, err := readBody[AppUsage](r)
		if err == nil {
			sort.Slice(a.Apps, func(i, j int) bool { return a.Apps[i].Size > a.Apps[j].Size })
			e.mu.Lock()
			e.apps = &a
			e.mu.Unlock()
			e.changed()
		}
		return nil, err
	})
}

func (e *Engine) reveal(p string) error {
	if e.opt.Hooks.Reveal == nil {
		return errors.New("Showing the folder isn't supported here.")
	}
	return e.opt.Hooks.Reveal(p)
}

func (e *Engine) describe(ps []string) []Entry {
	out := []Entry{}
	for _, p := range ps {
		i, err := os.Stat(p)
		if err != nil {
			continue
		}
		en := Entry{Name: filepath.Base(p), Path: p, Dir: i.IsDir(), Size: i.Size(), Mtime: i.ModTime().UnixMilli(), Kind: catNames[catOf(p)]}
		if en.Dir {
			en.Size, en.Kind = -1, "folder"
		}
		out = append(out, en)
	}
	return out
}

func (e *Engine) events(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	rc := http.NewResponseController(w)
	ch := make(chan struct{}, 1)
	ch <- struct{}{}
	e.subsMu.Lock()
	e.subs[ch] = true
	e.subsMu.Unlock()
	defer func() {
		e.subsMu.Lock()
		delete(e.subs, ch)
		e.lastUI = time.Now()
		e.subsMu.Unlock()
	}()
	last := ""
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ch:
		}
		b, _ := json.Marshal(e.Snapshot())
		if s := string(b); s != last {
			last = s
			fmt.Fprintf(w, "data: %s\n\n", s)
		} else {
			fmt.Fprint(w, ": \n\n")
		}
		if rc.Flush() != nil {
			return
		}
		time.Sleep(120 * time.Millisecond)
	}
}
