package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

type wireFile struct {
	Name  string `json:"name"` // slash separated, relative
	Size  int64  `json:"size"`
	Mtime int64  `json:"mtime"`
}

type offer struct {
	ID    string     `json:"id"`
	Files []wireFile `json:"files"`
}

const (
	stPreparing = "preparing"
	stWaiting   = "waiting"
	stActive    = "active"
	stDone      = "done"
	stDeclined  = "declined"
	stFailed    = "failed"
	stCancelled = "cancelled"
)

type recvFile struct {
	mu       sync.Mutex
	tmp      string
	received int64
	sum      hash.Hash
	closed   bool // finished or skipped
}

type transfer struct {
	id, dir, peerID, peerName string

	mu        sync.Mutex
	status    string
	files     []wireFile
	src       []string // sender: local path per file
	recv      []*recvFile
	total     int64
	bytes     int64
	doneFiles int
	skipped   []string
	current   string
	err       string
	savedTo   string
	firstPath string
	created   time.Time
	touched   time.Time
	rateAt    time.Time
	rateBytes int64
	rate      float64
	cancel    context.CancelFunc
	decided   chan struct{}
	staged    []string
}

type TransferState struct {
	ID        string   `json:"id"`
	Dir       string   `json:"dir"`
	PeerID    string   `json:"peerId"`
	PeerName  string   `json:"peerName"`
	Status    string   `json:"status"`
	Files     int      `json:"files"`
	DoneFiles int      `json:"doneFiles"`
	Bytes     int64    `json:"bytes"`
	Total     int64    `json:"total"`
	Rate      float64  `json:"rate"`
	Current   string   `json:"current"`
	Names     []string `json:"names"`
	Error     string   `json:"error"`
	Skipped   []string `json:"skipped"`
	SavedTo   string   `json:"savedTo"`
	FirstPath string   `json:"firstPath"`
	Created   int64    `json:"created"`
}

func (t *transfer) state() TransferState {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := TransferState{ID: t.id, Dir: t.dir, PeerID: t.peerID, PeerName: t.peerName, Status: t.status,
		Files: len(t.files), DoneFiles: t.doneFiles, Bytes: t.bytes, Total: t.total, Current: t.current,
		Error: t.err, SavedTo: t.savedTo, FirstPath: t.firstPath, Created: t.created.UnixMilli(), Names: []string{}, Skipped: []string{}}
	if t.status == stActive {
		s.Rate = t.rate
	}
	for i := 0; i < len(t.files) && i < 3; i++ {
		s.Names = append(s.Names, t.files[i].Name)
	}
	for i := 0; i < len(t.skipped) && i < 20; i++ {
		s.Skipped = append(s.Skipped, t.skipped[i])
	}
	return s
}

func (t *transfer) live() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.status == stPreparing || t.status == stWaiting || t.status == stActive
}

// progress adds n bytes and reports whether the UI should refresh.
func (t *transfer) progress(n int64) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	t.bytes += n
	t.touched = now
	if t.rateAt.IsZero() {
		t.rateAt, t.rateBytes = now, t.bytes
		return true
	}
	if d := now.Sub(t.rateAt); d > 400*time.Millisecond {
		r := float64(t.bytes-t.rateBytes) / d.Seconds()
		if r < 0 {
			r = 0
		}
		if t.rate == 0 {
			t.rate = r
		} else {
			t.rate = t.rate*0.6 + r*0.4
		}
		t.rateAt, t.rateBytes = now, t.bytes
		return true
	}
	return false
}

// end moves a live transfer to a final status, once.
func (e *Engine) end(t *transfer, status, msg string) bool {
	t.mu.Lock()
	if t.status == stDone || t.status == stDeclined || t.status == stFailed || t.status == stCancelled {
		t.mu.Unlock()
		return false
	}
	wasWaiting := t.status == stWaiting
	t.status, t.err, t.current = status, msg, ""
	staged := t.staged
	cancel := t.cancel
	if wasWaiting && t.decided != nil {
		close(t.decided)
		t.decided = nil
	}
	t.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if t.dir == "recv" {
		go e.dropParts(t)
	}
	for _, s := range staged {
		os.RemoveAll(s)
	}
	e.updateBusy()
	return true
}

func (e *Engine) dropParts(t *transfer) {
	for _, f := range t.recv {
		f.mu.Lock()
		f.closed = true
		f.mu.Unlock()
	}
	os.RemoveAll(filepath.Join(e.incomingDir(), t.id))
	os.Remove(e.incomingDir()) // only succeeds when empty
}

func (e *Engine) findTransfer(id string) *transfer {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, t := range e.transfers {
		if t.id == id {
			return t
		}
	}
	return nil
}

func (e *Engine) addTransfer(t *transfer) {
	e.mu.Lock()
	e.transfers = append(e.transfers, t)
	// Keep the history short; never drop something that is still running.
	for i := 0; len(e.transfers) > 50 && i < len(e.transfers); {
		if !e.transfers[i].live() {
			e.transfers = append(e.transfers[:i], e.transfers[i+1:]...)
		} else {
			i++
		}
	}
	e.mu.Unlock()
	e.updateBusy()
}

// ClearHistory forgets finished transfers. Files are not touched.
func (e *Engine) ClearHistory() {
	e.mu.Lock()
	var keep []*transfer
	for _, t := range e.transfers {
		if t.live() {
			keep = append(keep, t)
		}
	}
	e.transfers = keep
	e.mu.Unlock()
	e.changed()
}

// ---- sending ----

func (e *Engine) Send(to string, paths []string) (string, error) {
	if !e.isTrusted(to) {
		return "", errors.New("Pair with that device first.")
	}
	if len(paths) == 0 {
		return "", errors.New("Choose something to send first.")
	}
	e.mu.Lock()
	p := *e.peers[to]
	e.mu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	t := &transfer{id: randomHex(12), dir: "send", peerID: to, peerName: p.Name, status: stPreparing,
		created: time.Now(), touched: time.Now(), cancel: cancel}
	for _, s := range paths {
		if under(e.stagingDir(), s) {
			t.staged = append(t.staged, s)
		}
	}
	e.addTransfer(t)
	go e.runSend(ctx, t, paths)
	return t.id, nil
}

// expand turns the chosen files and folders into a flat list.
func (t *transfer) expand(ctx context.Context, paths []string) {
	var files []wireFile
	var src, skipped []string
	var total int64
	add := func(p, rel string, i fs.FileInfo) {
		if !fileLike(i.Mode()) {
			return
		}
		files = append(files, wireFile{rel, i.Size(), i.ModTime().UnixMilli()})
		src = append(src, p)
		total += i.Size()
	}
	for _, root := range paths {
		i, err := os.Stat(root)
		if err != nil {
			skipped = append(skipped, filepath.Base(root))
			continue
		}
		if !i.IsDir() {
			add(root, filepath.Base(root), i)
			continue
		}
		top := filepath.Base(root)
		if top == "." || top == string(filepath.Separator) || strings.HasSuffix(top, ":") {
			top = "Drive"
		}
		filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			rel, _ := filepath.Rel(root, p)
			rel = path.Join(top, filepath.ToSlash(rel))
			if err != nil {
				skipped = append(skipped, rel)
				return nil
			}
			if fileLike(d.Type()) {
				if i, err := d.Info(); err == nil {
					add(p, rel, i)
				} else {
					skipped = append(skipped, rel)
				}
			}
			return nil
		})
	}
	t.mu.Lock()
	t.files, t.src, t.skipped, t.total = files, src, skipped, total
	t.mu.Unlock()
}

func (e *Engine) runSend(ctx context.Context, t *transfer, paths []string) {
	t.expand(ctx, paths)
	if len(t.files) == 0 {
		e.end(t, stFailed, "There was nothing to send: the selection is empty or can't be read.")
		return
	}
	c := e.client(t.peerID, nil)
	defer c.CloseIdleConnections()

	base := func() string {
		e.mu.Lock()
		defer e.mu.Unlock()
		if p := e.peers[t.peerID]; p != nil {
			return "https://" + p.Addr
		}
		return "https://invalid"
	}
	t.mu.Lock()
	if t.status == stPreparing {
		t.status = stWaiting
	}
	t.mu.Unlock()
	e.changed()

	fail := func(err error) {
		if ctx.Err() != nil {
			return
		}
		var he *httpError
		if errors.As(err, &he) && he.code == http.StatusGone {
			e.end(t, stCancelled, t.peerName+" cancelled the transfer.")
			return
		}
		if errors.As(err, &he) && he.code == http.StatusInsufficientStorage {
			e.end(t, stFailed, he.msg)
			return
		}
		e.end(t, stFailed, friendly(err, t.peerName))
	}

	var ans struct {
		Status string `json:"status"`
	}
	if err := call(ctx, c, "POST", base()+"/p/offer", offer{t.id, t.files}, &ans); err != nil {
		fail(err)
		return
	}
	misses := 0
	for ans.Status == stWaiting {
		if err := call(ctx, c, "GET", base()+"/p/offer/"+t.id, nil, &ans); err != nil {
			if misses++; misses > 5 || ctx.Err() != nil {
				fail(err)
				return
			}
			time.Sleep(time.Second)
		} else {
			misses = 0
		}
	}
	switch ans.Status {
	case stActive:
	case stDeclined:
		e.end(t, stDeclined, t.peerName+" declined.")
		return
	default:
		e.end(t, stCancelled, t.peerName+" cancelled the transfer.")
		return
	}
	t.mu.Lock()
	t.status = stActive
	t.mu.Unlock()
	e.changed()

	for i := range t.files {
		if err := e.sendFile(ctx, c, base, t, i); err != nil {
			fail(err)
			return
		}
	}
	e.end(t, stDone, "")
}

type fileReadError struct{ error }

// sendFile delivers one file, resuming where the receiver left off after a drop.
func (e *Engine) sendFile(ctx context.Context, c *http.Client, base func() string, t *transfer, i int) error {
	wf := t.files[i]
	t.mu.Lock()
	t.current = wf.Name
	t.mu.Unlock()
	url := func() string { return base() + "/p/file/" + t.id + "/" + strconv.Itoa(i) }
	skip := func(counted int64) error {
		t.progress(-counted)
		t.mu.Lock()
		t.skipped = append(t.skipped, wf.Name)
		t.total -= wf.Size
		t.mu.Unlock()
		return call(ctx, c, "POST", url()+"/skip", nil, nil)
	}

	var counted int64 // bytes of this file included in t.bytes
	var offset int64
	fails := 0
	for {
		sum, err := e.sendFrom(ctx, c, url(), t, i, offset, &counted)
		if err == nil {
			err = call(ctx, c, "POST", url()+"/done", map[string]string{"sha256": sum}, nil)
			if err == nil {
				t.mu.Lock()
				t.doneFiles++
				t.mu.Unlock()
				e.changed()
				return nil
			}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var fe fileReadError
		if errors.As(err, &fe) {
			return skip(counted)
		}
		var he *httpError
		if errors.As(err, &he) && he.code != http.StatusConflict && he.code != http.StatusUnprocessableEntity {
			return err
		}
		if fails++; fails > 8 {
			return err
		}
		wait := time.Duration(min(fails*fails, 15)) * time.Second / 2
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
		var st struct {
			Received int64 `json:"received"`
			Closed   bool  `json:"closed"`
		}
		if serr := call(ctx, c, "GET", url(), nil, &st); serr != nil {
			if errors.As(serr, &he) {
				return serr
			}
			continue // still unreachable; offset is refreshed on the next round
		}
		if st.Closed { // the receipt was lost, not the file
			t.progress(wf.Size - counted)
			t.mu.Lock()
			t.doneFiles++
			t.mu.Unlock()
			return nil
		}
		offset = st.Received
		t.progress(offset - counted)
		counted = offset
	}
}

func (e *Engine) sendFrom(ctx context.Context, c *http.Client, url string, t *transfer, i int, offset int64, counted *int64) (string, error) {
	f, err := os.Open(t.src[i])
	if err != nil {
		return "", fileReadError{err}
	}
	defer f.Close()
	size := t.files[i].Size
	sum := sha256.New()
	if offset > 0 {
		if _, err := io.CopyN(sum, f, offset); err != nil {
			return "", fileReadError{err}
		}
	}
	if offset < size {
		body := &sendReader{f: f, left: size - offset, sum: sum, onRead: func(n int) {
			*counted += int64(n)
			if t.progress(int64(n)) {
				e.changed()
			}
		}}
		req, err := http.NewRequestWithContext(ctx, "PUT", url+"?offset="+strconv.FormatInt(offset, 10), body)
		if err != nil {
			return "", err
		}
		req.ContentLength = size - offset
		res, err := c.Do(req)
		if body.err != nil {
			if res != nil {
				res.Body.Close()
			}
			return "", fileReadError{body.err}
		}
		if err != nil {
			return "", err
		}
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 500))
		res.Body.Close()
		if res.StatusCode != 200 {
			return "", &httpError{res.StatusCode, strings.TrimSpace(string(msg))}
		}
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

type sendReader struct {
	f      *os.File
	left   int64
	sum    hash.Hash
	onRead func(int)
	err    error
}

func (r *sendReader) Close() error { return nil }

// Read hashes and counts the bytes as they go out.
func (r *sendReader) Read(b []byte) (int, error) {
	if r.left == 0 {
		return 0, io.EOF
	}
	if int64(len(b)) > r.left {
		b = b[:r.left]
	}
	n, err := r.f.Read(b)
	r.sum.Write(b[:n])
	r.left -= int64(n)
	r.onRead(n)
	if err != nil && r.left > 0 { // the file shrank or the disk failed
		r.err = err
		if err == io.EOF {
			r.err = io.ErrUnexpectedEOF
		}
		return n, r.err
	}
	return n, nil
}

// ---- receiving ----

func (e *Engine) pOffer(w http.ResponseWriter, r *http.Request, from string) {
	var o offer
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<20)).Decode(&o) != nil ||
		len(o.Files) == 0 || !isHex(o.ID, 24) {
		http.Error(w, "bad request", 400)
		return
	}
	if old := e.findTransfer(o.ID); old != nil {
		http.Error(w, "duplicate", 400)
		return
	}
	var total int64
	for i := range o.Files {
		if o.Files[i].Size < 0 || total+o.Files[i].Size < total {
			http.Error(w, "bad size", 400)
			return
		}
		total += o.Files[i].Size
		o.Files[i].Name = cleanRel(o.Files[i].Name)
	}
	e.mu.Lock()
	saveDir, auto := e.cfg.SaveDir, e.cfg.AutoAccept
	name := e.cfg.Trusted[from].Name
	me := e.cfg.Name
	e.mu.Unlock()
	if err := os.MkdirAll(saveDir, 0o755); err != nil {
		http.Error(w, me+" can't write to its save folder.", http.StatusInsufficientStorage)
		return
	}
	if _, free, err := diskSpace(saveDir); err == nil && uint64(total) > free {
		http.Error(w, fmt.Sprintf("%s doesn't have enough free space: %s needed, %s free.", me, human(total), human(int64(free))), http.StatusInsufficientStorage)
		return
	}
	t := &transfer{id: o.ID, dir: "recv", peerID: from, peerName: name, status: stWaiting, files: o.Files,
		total: total, created: time.Now(), touched: time.Now(), decided: make(chan struct{}), savedTo: saveDir}
	t.recv = make([]*recvFile, len(o.Files))
	for i := range t.recv {
		t.recv[i] = &recvFile{}
	}
	e.addTransfer(t)
	if auto {
		e.AcceptTransfer(t.id)
	} else {
		what := o.Files[0].Name
		if len(o.Files) > 1 {
			what = fmt.Sprintf("%d files", len(o.Files))
		}
		e.notify(name+" wants to send you "+what, human(total)+". Open Space Bridge Link to accept.")
	}
	writeJSON(w, map[string]string{"status": t.state().Status})
}

func (e *Engine) AcceptTransfer(id string) {
	t := e.findTransfer(id)
	if t == nil || t.dir != "recv" {
		return
	}
	t.mu.Lock()
	if t.status == stWaiting {
		t.status, t.touched = stActive, time.Now()
		close(t.decided)
		t.decided = nil
	}
	t.mu.Unlock()
	e.updateBusy()
}

func (e *Engine) DeclineTransfer(id string) {
	if t := e.findTransfer(id); t != nil && t.dir == "recv" {
		e.end(t, stDeclined, "You declined.")
	}
}

func (e *Engine) CancelTransfer(id string) {
	t := e.findTransfer(id)
	if t == nil || !e.end(t, stCancelled, "You cancelled this transfer.") || t.dir != "send" {
		return
	}
	e.mu.Lock()
	addr := ""
	if p := e.peers[t.peerID]; p != nil {
		addr = p.Addr
	}
	e.mu.Unlock()
	go func() {
		c := e.client(t.peerID, nil)
		defer c.CloseIdleConnections()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		call(ctx, c, "POST", "https://"+addr+"/p/cancel/"+t.id, nil, nil)
	}()
}

// incoming returns a transfer only to the device that offered it.
func (e *Engine) incoming(w http.ResponseWriter, r *http.Request, from string) *transfer {
	t := e.findTransfer(r.PathValue("id"))
	if t == nil || t.dir != "recv" || t.peerID != from {
		http.Error(w, "transfer is gone", http.StatusGone)
		return nil
	}
	return t
}

func (e *Engine) pOfferStatus(w http.ResponseWriter, r *http.Request, from string) {
	t := e.incoming(w, r, from)
	if t == nil {
		return
	}
	t.mu.Lock()
	t.touched = time.Now()
	ch := t.decided
	t.mu.Unlock()
	if ch != nil {
		select {
		case <-ch:
		case <-r.Context().Done():
		case <-time.After(15 * time.Second):
		}
	}
	writeJSON(w, map[string]string{"status": t.state().Status})
}

func (e *Engine) pCancel(w http.ResponseWriter, r *http.Request, from string) {
	if t := e.incoming(w, r, from); t != nil {
		e.end(t, stCancelled, t.peerName+" cancelled the transfer.")
		writeJSON(w, struct{}{})
	}
}

func (e *Engine) incomingFile(w http.ResponseWriter, r *http.Request, from string) (*transfer, *recvFile, int) {
	t := e.incoming(w, r, from)
	if t == nil {
		return nil, nil, 0
	}
	i, err := strconv.Atoi(r.PathValue("idx"))
	if err != nil || i < 0 || i >= len(t.recv) {
		http.Error(w, "bad file", 400)
		return nil, nil, 0
	}
	t.mu.Lock()
	st := t.status
	t.touched = time.Now()
	t.mu.Unlock()
	// A finished transfer still answers so a lost receipt can be recovered.
	if st != stActive && st != stDone {
		http.Error(w, "transfer is over", http.StatusGone)
		return nil, nil, 0
	}
	return t, t.recv[i], i
}

func (e *Engine) pFileStatus(w http.ResponseWriter, r *http.Request, from string) {
	_, f, _ := e.incomingFile(w, r, from)
	if f == nil {
		return
	}
	f.mu.Lock() // waits until an interrupted PUT has let go of the file
	defer f.mu.Unlock()
	writeJSON(w, map[string]any{"received": f.received, "closed": f.closed})
}

func (e *Engine) pPut(w http.ResponseWriter, r *http.Request, from string) {
	t, f, i := e.incomingFile(w, r, from)
	if f == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	off, _ := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	if f.closed || off != f.received {
		http.Error(w, "offset mismatch", http.StatusConflict)
		return
	}
	if f.sum == nil {
		dir := filepath.Join(e.incomingDir(), t.id)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			e.recvDiskError(w, t, err)
			return
		}
		f.tmp = filepath.Join(dir, strconv.Itoa(i)+".part")
		f.sum = sha256.New()
	}
	t.mu.Lock()
	t.current = t.files[i].Name
	t.mu.Unlock()
	out, err := os.OpenFile(f.tmp, os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		e.recvDiskError(w, t, err)
		return
	}
	defer out.Close()
	if _, err := out.Seek(off, io.SeekStart); err != nil {
		e.recvDiskError(w, t, err)
		return
	}
	rc := http.NewResponseController(w)
	left := t.files[i].Size - off
	buf := make([]byte, 512<<10)
	for left > 0 {
		rc.SetReadDeadline(time.Now().Add(20 * time.Second))
		n, rerr := r.Body.Read(buf[:min(int64(len(buf)), left)])
		if n > 0 {
			if _, err := out.Write(buf[:n]); err != nil {
				e.recvDiskError(w, t, err)
				return
			}
			f.sum.Write(buf[:n])
			f.received += int64(n)
			left -= int64(n)
			if t.progress(int64(n)) {
				e.changed()
			}
			if !t.live() {
				http.Error(w, "transfer is over", http.StatusGone)
				return
			}
		}
		if rerr != nil && left > 0 {
			return // the sender will ask how far we got and resume
		}
	}
	rc.SetReadDeadline(time.Time{})
	if err := out.Close(); err != nil {
		e.recvDiskError(w, t, err)
		return
	}
	w.WriteHeader(200)
}

func (e *Engine) recvDiskError(w http.ResponseWriter, t *transfer, err error) {
	e.mu.Lock()
	me := e.cfg.Name
	e.mu.Unlock()
	e.end(t, stFailed, "Couldn't save the file: "+err.Error())
	http.Error(w, me+" couldn't save the file. Its storage may be full.", http.StatusInsufficientStorage)
}

func (e *Engine) pFileDone(w http.ResponseWriter, r *http.Request, from string) {
	t, f, i := e.incomingFile(w, r, from)
	if f == nil {
		return
	}
	var m struct {
		Sha256 string `json:"sha256"`
	}
	json.NewDecoder(io.LimitReader(r.Body, 1<<10)).Decode(&m)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		writeJSON(w, struct{}{})
		return
	}
	wf := t.files[i]
	if f.received != wf.Size {
		http.Error(w, "incomplete", http.StatusConflict)
		return
	}
	if f.sum == nil { // empty file
		f.sum = sha256.New()
		dir := filepath.Join(e.incomingDir(), t.id)
		os.MkdirAll(dir, 0o755)
		f.tmp = filepath.Join(dir, strconv.Itoa(i)+".part")
		if err := os.WriteFile(f.tmp, nil, 0o644); err != nil {
			e.recvDiskError(w, t, err)
			return
		}
	}
	if hex.EncodeToString(f.sum.Sum(nil)) != m.Sha256 {
		// Damaged on the way: start this file again.
		t.progress(-f.received)
		f.sum, f.received = nil, 0
		os.Remove(f.tmp)
		http.Error(w, "checksum mismatch", http.StatusUnprocessableEntity)
		return
	}
	dst, err := placeFile(f.tmp, filepath.Join(t.savedTo, filepath.FromSlash(wf.Name)))
	if err != nil {
		e.recvDiskError(w, t, err)
		return
	}
	if wf.Mtime > 0 {
		mt := time.UnixMilli(wf.Mtime)
		os.Chtimes(dst, mt, mt)
	}
	f.closed = true
	t.mu.Lock()
	t.doneFiles++
	if t.firstPath == "" {
		t.firstPath = dst
	}
	t.mu.Unlock()
	if e.opt.Hooks.FileSaved != nil {
		e.opt.Hooks.FileSaved(dst)
	}
	e.lib.invalidate()
	e.recvMaybeDone(t)
	writeJSON(w, struct{}{})
}

func (e *Engine) pFileSkip(w http.ResponseWriter, r *http.Request, from string) {
	t, f, i := e.incomingFile(w, r, from)
	if f == nil {
		return
	}
	f.mu.Lock()
	if !f.closed {
		f.closed = true
		t.progress(-f.received)
		t.mu.Lock()
		t.skipped = append(t.skipped, t.files[i].Name)
		t.total -= t.files[i].Size
		t.mu.Unlock()
		os.Remove(f.tmp)
	}
	f.mu.Unlock()
	e.recvMaybeDone(t)
	writeJSON(w, struct{}{})
}

func (e *Engine) recvMaybeDone(t *transfer) {
	t.mu.Lock()
	all := t.doneFiles+len(t.skipped) >= len(t.files)
	n := t.doneFiles
	t.mu.Unlock()
	if all && e.end(t, stDone, "") {
		e.notify(fmt.Sprintf("Received %d %s from %s", n, plural(n, "file", "files"), t.peerName), "Saved to "+t.savedTo)
	}
	e.changed()
}

// expireIdle ends incoming transfers whose sender has vanished.
func (e *Engine) expireIdle() {
	e.mu.Lock()
	ts := append([]*transfer(nil), e.transfers...)
	e.mu.Unlock()
	for _, t := range ts {
		t.mu.Lock()
		idle := t.dir == "recv" && time.Since(t.touched) > 2*time.Minute
		t.mu.Unlock()
		if idle && t.live() {
			e.end(t, stFailed, "The connection to "+t.peerName+" was lost.")
		}
	}
}

// ---- file naming ----

// placeFile moves src to want, adding " (1)" and so on instead of overwriting.
func placeFile(src, want string) (string, error) {
	if err := os.MkdirAll(filepath.Dir(want), 0o755); err != nil {
		return "", err
	}
	ext := filepath.Ext(want)
	stem := strings.TrimSuffix(want, ext)
	for n := 0; n < 10000; n++ {
		dst := want
		if n > 0 {
			dst = fmt.Sprintf("%s (%d)%s", stem, n, ext)
		}
		// Reserve the name first so two transfers can't claim the same one.
		f, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		f.Close()
		if err := os.Rename(src, dst); err != nil {
			os.Remove(dst)
			return "", err
		}
		return dst, nil
	}
	return "", errors.New("too many files with the same name")
}

var reserved = map[string]bool{"con": true, "prn": true, "aux": true, "nul": true,
	"com1": true, "com2": true, "com3": true, "com4": true, "com5": true, "com6": true, "com7": true, "com8": true, "com9": true,
	"lpt1": true, "lpt2": true, "lpt3": true, "lpt4": true, "lpt5": true, "lpt6": true, "lpt7": true, "lpt8": true, "lpt9": true}

// cleanRel makes a name from another device safe to create here: it can never
// climb out of the save folder and is valid on both Windows and Android.
func cleanRel(s string) string {
	var out []string
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == '/' || r == '\\' }) {
		p = strings.Map(func(r rune) rune {
			if r < 32 || strings.ContainsRune(`<>:"|?*`, r) {
				return '_'
			}
			return r
		}, strings.ToValidUTF8(p, "_"))
		p = strings.TrimRight(p, ". ")
		if p == "" {
			continue
		}
		if len(p) > 200 {
			ext := filepath.Ext(p)
			if len(ext) > 20 {
				ext = ""
			}
			p = strings.ToValidUTF8(p[:200-len(ext)], "") + ext
		}
		base, _, _ := strings.Cut(p, ".")
		if reserved[strings.ToLower(strings.TrimSpace(base))] {
			p = "_" + p
		}
		out = append(out, p)
	}
	if len(out) > 40 {
		out = out[len(out)-40:]
	}
	if len(out) == 0 {
		return "unnamed"
	}
	return strings.Join(out, "/")
}

func under(dir, p string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func isHex(s string, n int) bool {
	_, err := hex.DecodeString(s)
	return err == nil && len(s) == n
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func human(n int64) string {
	u := 1024.0
	v := float64(n)
	for _, s := range []string{"bytes", "KB", "MB", "GB"} {
		if v < u {
			if s == "bytes" || v >= 100 {
				return fmt.Sprintf("%.0f %s", v, s)
			}
			return fmt.Sprintf("%.1f %s", v, s)
		}
		v /= u
	}
	return fmt.Sprintf("%.1f TB", v)
}

var isWindows = runtime.GOOS == "windows"
