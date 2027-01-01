package engine

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"strconv"

	_ "golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const thumbSide = 320

var thumbSem = make(chan struct{}, 3)

// Thumb returns a small JPEG for an image file, cached on disk.
func (e *Engine) Thumb(path string) ([]byte, error) {
	i, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if _, online := diskSize(i); online > 0 || catOf(path) != catPhotos {
		return nil, errors.New("no preview")
	}
	dir := filepath.Join(e.opt.DataDir, "thumbs")
	cache := filepath.Join(dir, hashHex(path + "|" + strconv.FormatInt(i.ModTime().UnixNano(), 36) + "|" + strconv.FormatInt(i.Size(), 36))[:32]+".jpg")
	if b, err := os.ReadFile(cache); err == nil {
		return b, nil
	}
	thumbSem <- struct{}{}
	defer func() { <-thumbSem }()
	b, err := makeThumb(path)
	if err != nil {
		return nil, err
	}
	if os.MkdirAll(dir, 0o700) == nil {
		os.WriteFile(cache, b, 0o600)
	}
	return b, nil
}

func makeThumb(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	head := make([]byte, 128<<10)
	n, _ := io.ReadFull(f, head)
	orient, small := exifInfo(head[:n])
	f.Seek(0, io.SeekStart)
	c, _, err := image.DecodeConfig(f)
	if err != nil {
		return nil, err
	}
	if c.Width*c.Height > 120_000_000 {
		return nil, errors.New("too large to preview")
	}
	var src image.Image
	if small != nil && c.Width*c.Height > 4_000_000 {
		src, _ = jpeg.Decode(bytes.NewReader(small)) // the camera's own preview: much faster
	}
	if src == nil {
		f.Seek(0, io.SeekStart)
		if src, _, err = image.Decode(f); err != nil {
			return nil, err
		}
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if m := max(w, h); m > thumbSide {
		w, h = max(w*thumbSide/m, 1), max(h*thumbSide/m, 1)
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), image.White, image.Point{}, draw.Src)
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, b, draw.Over, nil)
	var out bytes.Buffer
	err = jpeg.Encode(&out, turn(dst, orient), &jpeg.Options{Quality: 78})
	return out.Bytes(), err
}

// turn applies the EXIF orientation.
func turn(m *image.RGBA, o int) image.Image {
	if o < 2 || o > 8 {
		return m
	}
	w, h := m.Rect.Dx(), m.Rect.Dy()
	W, H := w, h
	if o >= 5 {
		W, H = h, w
	}
	d := image.NewRGBA(image.Rect(0, 0, W, H))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var X, Y int
			switch o {
			case 2:
				X, Y = w-1-x, y
			case 3:
				X, Y = w-1-x, h-1-y
			case 4:
				X, Y = x, h-1-y
			case 5:
				X, Y = y, x
			case 6:
				X, Y = h-1-y, x
			case 7:
				X, Y = h-1-y, w-1-x
			case 8:
				X, Y = y, w-1-x
			}
			copy(d.Pix[d.PixOffset(X, Y):][:4], m.Pix[m.PixOffset(x, y):][:4])
		}
	}
	return d
}

// exifInfo reads the orientation and embedded preview from a JPEG header.
func exifInfo(b []byte) (orient int, thumb []byte) {
	if len(b) < 4 || b[0] != 0xff || b[1] != 0xd8 {
		return
	}
	for p := 2; p+4 <= len(b) && b[p] == 0xff; {
		n := int(b[p+2])<<8 | int(b[p+3])
		if b[p+1] == 0xda || n < 2 || p+2+n > len(b) {
			return
		}
		seg := b[p+4 : p+2+n]
		if b[p+1] == 0xe1 && len(seg) > 14 && string(seg[:6]) == "Exif\x00\x00" {
			return parseTIFF(seg[6:])
		}
		p += 2 + n
	}
	return
}

func parseTIFF(t []byte) (orient int, thumb []byte) {
	var bo binary.ByteOrder = binary.LittleEndian
	if string(t[:2]) == "MM" {
		bo = binary.BigEndian
	}
	ifd := func(off int) (tags map[uint16]int, next int) {
		tags = map[uint16]int{}
		if off < 8 || off+2 > len(t) {
			return
		}
		n := int(bo.Uint16(t[off:]))
		for i := 0; i < n; i++ {
			p := off + 2 + i*12
			if p+12 > len(t) {
				return
			}
			if bo.Uint16(t[p+2:]) == 3 {
				tags[bo.Uint16(t[p:])] = int(bo.Uint16(t[p+8:]))
			} else {
				tags[bo.Uint16(t[p:])] = int(bo.Uint32(t[p+8:]))
			}
		}
		if p := off + 2 + n*12; p+4 <= len(t) {
			next = int(bo.Uint32(t[p:]))
		}
		return
	}
	a, next := ifd(int(bo.Uint32(t[4:])))
	b, _ := ifd(next)
	if o, n := b[0x0201], b[0x0202]; o > 0 && n > 0 && o+n <= len(t) && o+n > 0 {
		thumb = t[o : o+n]
	}
	return a[0x0112], thumb
}
