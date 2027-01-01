package engine

import (
	"path/filepath"
	"strings"
)

// Storage categories. The order is fixed: the UI colours them by position.
const (
	catPhotos = iota
	catVideos
	catAudio
	catDocs
	catArchives
	catApps
	catOther
	catSystem
	nCat
)

var catNames = [nCat]string{"photos", "videos", "audio", "documents", "archives", "apps", "other", "system"}

var extCat = map[string]int8{}

func init() {
	for c, list := range map[int8]string{
		catPhotos: "jpg jpeg png gif webp bmp heic heif avif tif tiff svg raw dng cr2 cr3 nef arw orf rw2 raf psd ico jxl",
		catVideos: "mp4 mkv mov avi webm wmv flv m4v 3gp 3g2 mpg mpeg ts mts m2ts vob ogv",
		catAudio:  "mp3 m4a aac wav flac ogg oga opus wma amr aif aiff mid midi m4b ape",
		catDocs: "pdf doc docx xls xlsx ppt pptx odt ods odp txt md rtf csv epub mobi azw3 html htm xml json " +
			"pages numbers key tex log one vsdx",
		catArchives: "zip rar 7z tar gz bz2 xz zst iso img cab tgz dmg vhd vhdx apk xapk apks aab msi msix",
		catApps:     "exe dll sys so jar obb dex ocx drv",
	} {
		for _, x := range strings.Fields(list) {
			extCat[x] = c
		}
	}
}

func catOf(name string) int8 {
	if c, ok := extCat[strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))]; ok {
		return c
	}
	return catOther
}
