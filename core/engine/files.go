package engine

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Root is a drive, or a phone's shared storage.
type Root struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	Kind  string `json:"kind"` // fixed, removable
	Total int64  `json:"total"`
	Free  int64  `json:"free"`
}

type Place struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Icon string `json:"icon"`
}

func (e *Engine) Roots() []Root {
	rs := e.opt.Roots
	if len(rs) == 0 {
		rs = systemRoots()
	}
	e.mu.Lock()
	apps := e.apps
	e.mu.Unlock()
	out := []Root{}
	for _, r := range rs {
		if t, f, err := diskSpace(r.Path); err == nil && t > 0 {
			r.Total, r.Free = int64(t), int64(f)
			if apps != nil && apps.Total > 0 && e.isPrimaryRoot(r.Path) {
				r.Total, r.Free = apps.Total, apps.Free
			}
			out = append(out, r)
		}
	}
	return out
}

func (e *Engine) isPrimaryRoot(p string) bool {
	return e.opt.Platform == "android" && len(e.opt.Roots) > 0 && samePath(e.opt.Roots[0].Path, p)
}

func (e *Engine) Places() []Place {
	var ps []Place
	if e.opt.Platform == "android" && len(e.opt.Roots) > 0 {
		b := e.opt.Roots[0].Path
		ps = []Place{{"Camera", b + "/DCIM", "pictures"}, {"Pictures", b + "/Pictures", "pictures"},
			{"Movies", b + "/Movies", "videos"}, {"Music", b + "/Music", "music"},
			{"Documents", b + "/Documents", "documents"}, {"Downloads", b + "/Download", "downloads"},
			{"WhatsApp", b + "/Android/media/com.whatsapp/WhatsApp/Media", "folder"}}
	} else {
		ps = systemPlaces()
	}
	out := []Place{}
	for _, p := range ps {
		if i, err := os.Stat(p.Path); err == nil && i.IsDir() {
			out = append(out, p)
		}
	}
	return out
}

type Entry struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	Dir   bool   `json:"dir"`
	Size  int64  `json:"size"` // -1: folder size not known yet
	Mtime int64  `json:"mtime"`
	Kind  string `json:"kind"`
	Cloud bool   `json:"cloud,omitempty"`
}

type Listing struct {
	Path    string  `json:"path"`
	Parent  string  `json:"parent"`
	Entries []Entry `json:"entries"`
	Scanned bool    `json:"scanned"`
}

func (e *Engine) Browse(path string) (*Listing, error) {
	if !filepath.IsAbs(path) {
		return nil, errors.New("Enter a full path, such as C:\\Users.")
	}
	path = filepath.Clean(path)
	ents, err := os.ReadDir(path)
	if err != nil {
		switch {
		case errors.Is(err, fs.ErrPermission):
			return nil, errors.New("The system doesn't allow access to this folder.")
		case errors.Is(err, fs.ErrNotExist):
			return nil, errors.New("This folder doesn't exist any more.")
		}
		return nil, errors.New("Can't open this folder.")
	}
	l := &Listing{Path: path, Entries: []Entry{}}
	if p := filepath.Dir(path); p != path {
		l.Parent = p
	}
	sizes := map[string]int64{}
	if s := e.scanFor(path); s != nil {
		if n := s.find(path); n != nil {
			l.Scanned = true
			for _, k := range n.kids {
				sizes[k.name] = k.size()
			}
		}
	}
	for _, d := range ents {
		i, err := d.Info()
		if err != nil || hiddenFile(d.Name(), i) || !(d.IsDir() || fileLike(d.Type())) {
			continue
		}
		en := Entry{Name: d.Name(), Path: filepath.Join(path, d.Name()), Dir: d.IsDir(), Mtime: i.ModTime().UnixMilli()}
		if en.Dir {
			en.Size, en.Kind = -1, "folder"
			if s, ok := sizes[en.Name]; ok {
				en.Size = s
			}
		} else {
			_, online := diskSize(i)
			en.Size, en.Kind, en.Cloud = i.Size(), catNames[catOf(en.Name)], online > 0
		}
		l.Entries = append(l.Entries, en)
	}
	return l, nil
}

// ---- library: recent media across the usual folders ----

type libraryCache struct {
	mu   sync.Mutex
	at   time.Time
	kind map[string][]Entry
}

func (l *libraryCache) invalidate() {
	l.mu.Lock()
	l.at = time.Time{}
	l.mu.Unlock()
}

func (e *Engine) Library(kind string, offset, limit int) ([]Entry, int) {
	l := &e.lib
	l.mu.Lock()
	defer l.mu.Unlock()
	if time.Since(l.at) > time.Minute {
		l.kind = e.collectLibrary()
		l.at = time.Now()
	}
	all := l.kind[kind]
	a := min(max(offset, 0), len(all))
	return all[a:min(a+limit, len(all))], len(all)
}

func (e *Engine) collectLibrary() map[string][]Entry {
	var starts []string
	if e.opt.Platform == "android" {
		for _, r := range e.opt.Roots {
			starts = append(starts, r.Path)
		}
	} else {
		for _, p := range systemPlaces() {
			starts = append(starts, p.Path)
		}
		e.mu.Lock()
		starts = append(starts, e.cfg.SaveDir)
		e.mu.Unlock()
	}
	out := map[string][]Entry{}
	seen := map[string]bool{}
	for _, s := range starts {
		filepath.WalkDir(s, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			name := d.Name()
			if d.IsDir() {
				if seen[p] || (p != s && (strings.HasPrefix(name, ".") || name == "node_modules" || name == "AppData")) ||
					(strings.HasSuffix(p, "/Android/data") || strings.HasSuffix(p, "/Android/obb")) {
					return fs.SkipDir
				}
				seen[p] = true
				return nil
			}
			if !fileLike(d.Type()) || strings.HasPrefix(name, ".") {
				return nil
			}
			c := catOf(name)
			if c > catDocs {
				return nil
			}
			if i, err := d.Info(); err == nil && !hiddenFile(name, i) {
				_, online := diskSize(i)
				out[catNames[c]] = append(out[catNames[c]], Entry{Name: name, Path: p, Size: i.Size(),
					Mtime: i.ModTime().UnixMilli(), Kind: catNames[c], Cloud: online > 0})
			}
			return nil
		})
	}
	for _, l := range out {
		sort.Slice(l, func(i, j int) bool { return l[i].Mtime > l[j].Mtime })
	}
	return out
}
