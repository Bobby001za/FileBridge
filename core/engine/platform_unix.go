//go:build !windows

package engine

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

func diskSize(i fs.FileInfo) (here, online int64) {
	if s, ok := i.Sys().(*syscall.Stat_t); ok {
		return min(i.Size(), int64(s.Blocks)*512), 0
	}
	return i.Size(), 0
}

func fileLike(m fs.FileMode) bool { return m.IsRegular() }

func hiddenFile(name string, i fs.FileInfo) bool { return strings.HasPrefix(name, ".") }

func diskSpace(p string) (total, free uint64, err error) {
	var s syscall.Statfs_t
	if err = syscall.Statfs(p, &s); err != nil {
		return
	}
	return s.Blocks * uint64(s.Bsize), s.Bavail * uint64(s.Bsize), nil
}

func systemRoots() []Root { return []Root{{Name: "Computer", Path: "/", Kind: "fixed"}} }

func systemPlaces() []Place {
	h, _ := os.UserHomeDir()
	var out []Place
	for _, n := range []string{"Desktop", "Downloads", "Documents", "Pictures", "Music", "Videos"} {
		out = append(out, Place{n, filepath.Join(h, n), strings.ToLower(n)})
	}
	return out
}

func forcedCat(name string, depth int) int8 { return -1 }

// skipScan leaves out what Android already counts as part of an app.
func skipScan(root, full, name string, depth int) bool {
	rel, _ := filepath.Rel(root, full)
	return rel == "Android/data" || rel == "Android/obb" || (root == "/" && (rel == "proc" || rel == "sys" || rel == "dev"))
}

func DefaultSaveDir() string {
	h, _ := os.UserHomeDir()
	return filepath.Join(h, "Downloads", "Space Bridge Link")
}
