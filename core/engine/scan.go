package engine

import (
	"container/heap"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type dirNode struct {
	name   string
	parent *dirNode
	kids   []*dirNode
	bytes  [nCat]int64
	files  int64
}

func (n *dirNode) size() (s int64) {
	for _, b := range n.bytes {
		s += b
	}
	return
}

type bigFile struct {
	Path  string `json:"path"`
	Name  string `json:"name"`
	Size  int64  `json:"size"`
	Mtime int64  `json:"mtime"`
	Kind  string `json:"kind"`
}

type bigHeap []bigFile

func (h bigHeap) Len() int           { return len(h) }
func (h bigHeap) Less(i, j int) bool { return h[i].Size < h[j].Size }
func (h bigHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *bigHeap) Push(x any)        { *h = append(*h, x.(bigFile)) }
func (h *bigHeap) Pop() any          { o := *h; x := o[len(o)-1]; *h = o[:len(o)-1]; return x }

const keepBig = 100

type scan struct {
	root    string
	node    *dirNode
	files   atomic.Int64
	bytes   atomic.Int64
	skipped atomic.Int64 // folders we were not allowed to read
	cloud   atomic.Int64 // bytes that exist only online
	done    atomic.Bool
	stop    atomic.Bool
	started time.Time
	took    time.Duration
	total   uint64
	free    uint64

	mu    sync.Mutex
	big   [nCat]bigHeap
	floor [nCat]atomic.Int64
	sem   chan struct{}
	wg    sync.WaitGroup
}

type ScanStatus struct {
	Running bool  `json:"running"`
	Files   int64 `json:"files"`
	Bytes   int64 `json:"bytes"`
	Total   int64 `json:"total"`
	Used    int64 `json:"used"`
	Started int64 `json:"started"` // tells one scan from the next
}

func (s *scan) status() ScanStatus {
	return ScanStatus{!s.done.Load(), s.files.Load(), s.bytes.Load(), int64(s.total), int64(s.total - s.free), s.started.UnixMilli()}
}

// StartScan measures a whole drive in the background. Nothing is modified.
func (e *Engine) StartScan(root string) error {
	root = filepath.Clean(root)
	ok := false
	for _, r := range e.Roots() {
		ok = ok || samePath(r.Path, root)
	}
	if !ok {
		return errors.New("That drive is no longer available.")
	}
	total, free, err := diskSpace(root)
	if err != nil {
		return errors.New("Can't read that drive.")
	}
	workers := min(max(runtime.NumCPU()*2, 4), 16)
	s := &scan{root: root, node: &dirNode{name: root}, started: time.Now(), total: total, free: free,
		sem: make(chan struct{}, workers)}
	e.mu.Lock()
	if old := e.scans[root]; old != nil && !old.done.Load() {
		e.mu.Unlock()
		return nil
	}
	e.scans[root] = s
	e.mu.Unlock()
	go func() {
		tick := time.NewTicker(300 * time.Millisecond)
		defer tick.Stop()
		end := make(chan struct{})
		go func() {
			for {
				select {
				case <-tick.C:
					e.changed()
				case <-end:
					return
				}
			}
		}()
		s.walk(s.node, root, -1, 0)
		s.wg.Wait()
		sumUp(s.node)
		s.took = time.Since(s.started)
		close(end)
		s.done.Store(true)
		e.changed()
	}()
	return nil
}

func (s *scan) walk(n *dirNode, path string, forced int8, depth int) {
	f, err := os.Open(path)
	if err != nil {
		s.skipped.Add(1)
		return
	}
	for {
		ents, err := f.ReadDir(2048)
		for _, d := range ents {
			name := d.Name()
			if d.IsDir() {
				full := filepath.Join(path, name)
				if skipScan(s.root, full, name, depth) {
					continue
				}
				kid := &dirNode{name: name, parent: n}
				n.kids = append(n.kids, kid)
				k := forced
				if k < 0 {
					k = forcedCat(name, depth)
				}
				s.wg.Add(1)
				select {
				case s.sem <- struct{}{}:
					go func() {
						s.walk(kid, full, k, depth+1)
						<-s.sem
						s.wg.Done()
					}()
				default:
					s.walk(kid, full, k, depth+1)
					s.wg.Done()
				}
				continue
			}
			if !fileLike(d.Type()) {
				continue
			}
			i, err := d.Info()
			if err != nil {
				continue
			}
			size, online := diskSize(i)
			s.cloud.Add(online)
			c := forced
			if c < 0 {
				if c = forcedCat(name, depth); c < 0 {
					c = catOf(name)
				}
			}
			n.bytes[c] += size
			n.files++
			s.files.Add(1)
			s.bytes.Add(size)
			if size > s.floor[c].Load() && size > 1<<20 {
				s.keep(c, bigFile{filepath.Join(path, name), name, size, i.ModTime().UnixMilli(), catNames[catOf(name)]})
			}
		}
		if err != nil {
			break
		}
	}
	f.Close()
}

func (s *scan) keep(c int8, b bigFile) {
	s.mu.Lock()
	defer s.mu.Unlock()
	heap.Push(&s.big[c], b)
	if s.big[c].Len() > keepBig {
		heap.Pop(&s.big[c])
		s.floor[c].Store(s.big[c][0].Size)
	}
}

func sumUp(n *dirNode) {
	for _, k := range n.kids {
		sumUp(k)
		for c := range k.bytes {
			n.bytes[c] += k.bytes[c]
		}
		n.files += k.files
	}
}

// find locates a folder in a finished scan.
func (s *scan) find(path string) *dirNode {
	if samePath(path, s.root) {
		return s.node
	}
	if !under(s.root, path) {
		return nil
	}
	rel, _ := filepath.Rel(s.root, path)
	n := s.node
next:
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		for _, k := range n.kids {
			if sameName(k.name, part) {
				n = k
				continue next
			}
		}
		return nil
	}
	return n
}

func sameName(a, b string) bool {
	if isWindows {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func samePath(a, b string) bool { return sameName(filepath.Clean(a), filepath.Clean(b)) }

// scanFor returns the finished scan that covers path.
func (e *Engine) scanFor(path string) *scan {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, s := range e.scans {
		if s.done.Load() && (samePath(path, s.root) || under(s.root, path)) {
			return s
		}
	}
	return nil
}

// AppUsage is what Android reports about installed apps.
type AppUsage struct {
	Granted bool      `json:"granted"`
	Total   int64     `json:"total"` // whole device, including the system partition
	Free    int64     `json:"free"`
	Apps    []AppSize `json:"apps"`
}

type AppSize struct {
	Name  string `json:"name"`
	Pkg   string `json:"pkg"`
	Size  int64  `json:"size"`
	Cache int64  `json:"cache"`
}

type CatSize struct {
	Key  string `json:"key"`
	Size int64  `json:"size"`
}

type Report struct {
	Root        string    `json:"root"`
	Total       int64     `json:"total"`
	Used        int64     `json:"used"`
	Free        int64     `json:"free"`
	Files       int64     `json:"files"`
	Seconds     float64   `json:"seconds"`
	Skipped     int64     `json:"skipped"`
	Cloud       int64     `json:"cloud"`
	Cats        []CatSize `json:"cats"`
	Apps        []AppSize `json:"apps"`
	NeedsAccess bool      `json:"needsAccess"` // Android: app sizes not permitted yet
}

// Report turns a finished scan into the numbers behind the bar graph. The
// categories always add up to what the system says is used: space that no
// readable file explains is shown as system rather than silently dropped.
func (e *Engine) Report(root string) (*Report, error) {
	s := e.scanFor(root)
	if s == nil || !samePath(s.root, root) {
		return nil, errors.New("not scanned yet")
	}
	r := &Report{Root: s.root, Total: int64(s.total), Used: int64(s.total - s.free), Free: int64(s.free),
		Files: s.node.files, Seconds: s.took.Seconds(), Skipped: s.skipped.Load(), Cloud: s.cloud.Load(), Apps: []AppSize{}}
	cats := s.node.bytes
	e.mu.Lock()
	apps := e.apps
	e.mu.Unlock()
	if apps != nil && e.isPrimaryRoot(s.root) {
		if apps.Total > 0 {
			r.Total, r.Free = apps.Total, apps.Free
			r.Used = r.Total - r.Free
		}
		r.NeedsAccess = !apps.Granted
		if apps.Granted {
			r.Apps = apps.Apps
			for _, a := range apps.Apps {
				cats[catApps] += a.Size
			}
		}
	}
	var sum int64
	for _, c := range cats {
		sum += c
	}
	if gap := r.Used - sum; gap > 0 {
		cats[catSystem] += gap
	} else if gap < 0 {
		// Hard links and shared blocks can be counted twice. Take the excess
		// from the buckets where that happens.
		for _, c := range []int{catSystem, catApps, catOther} {
			cut := min(-gap, cats[c])
			cats[c] -= cut
			gap += cut
		}
	}
	for c, n := range catNames {
		r.Cats = append(r.Cats, CatSize{n, cats[c]})
	}
	return r, nil
}

type FolderSize struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	Size  int64  `json:"size"`
	Files int64  `json:"files"`
}

type FolderReport struct {
	Path    string       `json:"path"`
	Size    int64        `json:"size"`
	Folders []FolderSize `json:"folders"`
	Loose   int64        `json:"loose"` // files directly in this folder
	Biggest []bigFile    `json:"biggest"`
}

// Folder lists what is inside a folder by size, optionally for one category.
func (e *Engine) Folder(path, cat string) (*FolderReport, error) {
	s := e.scanFor(path)
	if s == nil {
		return nil, errors.New("not scanned yet")
	}
	n := s.find(path)
	if n == nil {
		return nil, errors.New("That folder wasn't there during the last scan.")
	}
	ci := -1
	for i, c := range catNames {
		if c == cat {
			ci = i
		}
	}
	size := func(n *dirNode) int64 {
		if ci >= 0 {
			return n.bytes[ci]
		}
		return n.size()
	}
	r := &FolderReport{Path: path, Size: size(n), Loose: size(n), Folders: []FolderSize{}, Biggest: []bigFile{}}
	for _, k := range n.kids {
		sz := size(k)
		r.Loose -= sz
		if sz > 0 {
			r.Folders = append(r.Folders, FolderSize{k.name, filepath.Join(path, k.name), sz, k.files})
		}
	}
	sort.Slice(r.Folders, func(i, j int) bool { return r.Folders[i].Size > r.Folders[j].Size })
	if len(r.Folders) > 200 {
		r.Folders = r.Folders[:200]
	}
	s.mu.Lock()
	for c := range s.big {
		if ci >= 0 && c != ci {
			continue
		}
		for _, b := range s.big[c] {
			if samePath(path, s.root) || under(path, b.Path) {
				r.Biggest = append(r.Biggest, b)
			}
		}
	}
	s.mu.Unlock()
	sort.Slice(r.Biggest, func(i, j int) bool { return r.Biggest[i].Size > r.Biggest[j].Size })
	if len(r.Biggest) > keepBig {
		r.Biggest = r.Biggest[:keepBig]
	}
	return r, nil
}
