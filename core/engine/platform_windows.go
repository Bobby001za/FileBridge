package engine

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

const (
	attrHidden  = 0x2
	attrSystem  = 0x4
	attrOffline = 0x1000
	attrRecall1 = 0x40000  // FILE_ATTRIBUTE_RECALL_ON_OPEN
	attrRecall2 = 0x400000 // FILE_ATTRIBUTE_RECALL_ON_DATA_ACCESS
)

func attrs(i fs.FileInfo) uint32 {
	if d, ok := i.Sys().(*syscall.Win32FileAttributeData); ok {
		return d.FileAttributes
	}
	return 0
}

// diskSize reports the space a file takes here, and the size of a file that is
// only a OneDrive placeholder. Placeholders must never be opened by us: reading
// one makes Windows download it.
func diskSize(i fs.FileInfo) (here, online int64) {
	if attrs(i)&(attrOffline|attrRecall1|attrRecall2) != 0 {
		return 0, i.Size()
	}
	return i.Size(), 0
}

// fileLike accepts OneDrive files, which Go reports as irregular.
func fileLike(m fs.FileMode) bool { return m.Type()&^fs.ModeIrregular == 0 }

func hiddenFile(name string, i fs.FileInfo) bool {
	return attrs(i)&(attrHidden|attrSystem) != 0 || name == ".filebridge-incoming"
}

func diskSpace(p string) (total, free uint64, err error) {
	u, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return 0, 0, err
	}
	var avail uint64
	err = windows.GetDiskFreeSpaceEx(u, &avail, &total, &free)
	return total, free, err
}

func systemRoots() []Root {
	var out []Root
	mask, _ := windows.GetLogicalDrives()
	for i := 0; i < 26; i++ {
		if mask&(1<<i) == 0 {
			continue
		}
		p := string(rune('A'+i)) + `:\`
		u, _ := windows.UTF16PtrFromString(p)
		kind, label := "fixed", "Local Disk"
		switch windows.GetDriveType(u) {
		case windows.DRIVE_FIXED:
		case windows.DRIVE_REMOVABLE:
			kind, label = "removable", "USB Drive"
		default:
			continue
		}
		var name [261]uint16
		if windows.GetVolumeInformation(u, &name[0], uint32(len(name)), nil, nil, nil, nil, 0) == nil {
			if s := windows.UTF16ToString(name[:]); s != "" {
				label = s
			}
		}
		out = append(out, Root{Name: label + " (" + p[:2] + ")", Path: p, Kind: kind})
	}
	return out
}

func systemPlaces() []Place {
	var out []Place
	for _, k := range []struct {
		id         *windows.KNOWNFOLDERID
		name, icon string
	}{
		{windows.FOLDERID_Desktop, "Desktop", "desktop"},
		{windows.FOLDERID_Downloads, "Downloads", "downloads"},
		{windows.FOLDERID_Documents, "Documents", "documents"},
		{windows.FOLDERID_Pictures, "Pictures", "pictures"},
		{windows.FOLDERID_Music, "Music", "music"},
		{windows.FOLDERID_Videos, "Videos", "videos"},
	} {
		if p, err := windows.KnownFolderPath(k.id, 0); err == nil {
			out = append(out, Place{k.name, p, k.icon})
		}
	}
	return out
}

// forcedCat classifies whole folders whose contents shouldn't be split by file
// type: the icons inside an app are part of the app, not photos.
func forcedCat(name string, depth int) int8 {
	n := strings.ToLower(name)
	if depth == 0 {
		switch n {
		case "windows", "windows.old", "$winreagent", "recovery", "system volume information", "boot", "efi",
			"pagefile.sys", "hiberfil.sys", "swapfile.sys", "$windows.~bt", "$windows.~ws", "perflogs", "$sysreset":
			return catSystem
		case "program files", "program files (x86)", "programdata", "xboxgames", "windowsapps":
			return catApps
		case "$recycle.bin":
			return catOther
		}
	}
	if n == "appdata" || n == "steamapps" || n == "node_modules" {
		return catApps
	}
	return -1
}

func skipScan(root, full, name string, depth int) bool { return false }

// DefaultSaveDir is Downloads\Space Bridge Link.
func DefaultSaveDir() string {
	if p, err := windows.KnownFolderPath(windows.FOLDERID_Downloads, 0); err == nil {
		return filepath.Join(p, "Space Bridge Link")
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, "Downloads", "Space Bridge Link")
}
