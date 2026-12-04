package machine

import (
	"image"
	"slices"
	"strings"
	"sync"
)

const (
	DefaultFramebufferSizeX = 64
	DefaultFramebufferSizeY = 32

	// White value in color.Gray
	grayColorLit = 255
)

type Framebuffer struct {
	mu     sync.Mutex
	data   [][]byte
	sizeX  int
	sizeY  int
	quirks Quirks
}

func NewFramebuffer(sizeX int, sizeY int, quirks Quirks) *Framebuffer {
	if sizeX <= 0 || sizeY <= 0 {
		return nil
	}
	f := &Framebuffer{
		sizeX:  sizeX,
		sizeY:  sizeY,
		quirks: quirks,
	}
	f.Clear()
	return f
}

func (f *Framebuffer) Clone() *Framebuffer {
	f.mu.Lock()
	defer f.mu.Unlock()
	tmpData := make([][]byte, f.sizeY)
	for i := range f.sizeY {
		tmpData[i] = slices.Clone(f.data[i])
	}
	return &Framebuffer{
		data:   tmpData,
		sizeX:  f.sizeX,
		sizeY:  f.sizeY,
		quirks: f.quirks,
	}
}

func (f *Framebuffer) Size() (int, int) {
	return f.sizeX, f.sizeY
}

func (f *Framebuffer) Clear() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.data = make([][]byte, f.sizeY)
	for i := range f.sizeY {
		f.data[i] = make([]byte, f.sizeX)
	}
}

func (f *Framebuffer) IsSet(x int, y int) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.data[y][x] > 0
}

func (f *Framebuffer) DrawSprite(x int, y int, sprite []byte) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	ret := false
	// Wrap start position for screen size
	x = x % f.sizeX
	y = y % f.sizeY
	var pixel byte
	var tmpX int
	var tmpY int
	for i := range len(sprite) {
		tmp := sprite[i]
		tmpY = y + i
		// Truncate or wrap past end of screen
		if tmpY >= f.sizeY {
			if f.quirks.ClipSprites {
				continue
			}
			tmpY = tmpY % f.sizeY
		}
		for j := range 8 {
			pixel = min(tmp&(0x80>>j), 1)
			if pixel == 0 {
				continue
			}
			tmpX = x + j
			// Truncate or wrap past end of screen
			if tmpX >= f.sizeX {
				if f.quirks.ClipSprites {
					continue
				}
				tmpX = tmpX % f.sizeX
			}
			if f.data[tmpY][tmpX] > 0 {
				// Flip the pixel and set the collision flag
				pixel = 0
				ret = true
			}
			f.data[tmpY][tmpX] = pixel
		}
	}
	return ret
}

func (f *Framebuffer) rowString(y int) string {
	out := make([]byte, f.sizeX)
	for x := range f.sizeX {
		if f.data[y][x] > 0 {
			out[x] = '#'
		} else {
			out[x] = '.'
		}
	}
	return string(out)
}

// String returns the framebuffer content as text, one line per row, with '#' for
// lit pixels and '.' for unlit ones.
func (f *Framebuffer) String() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var sb strings.Builder
	for y := range f.sizeY {
		sb.WriteString(f.rowString(y))
		sb.WriteByte('\n')
	}
	return sb.String()
}

func (f *Framebuffer) Image() image.Image {
	f.mu.Lock()
	defer f.mu.Unlock()
	pixData := make([]byte, f.sizeX*f.sizeY)
	for i := range f.data {
		for j, pixel := range f.data[i] {
			if pixel > 0 {
				// Set value to "lit" value for color.Gray
				pixel = grayColorLit
			}
			pixData[(i*f.sizeX)+j] = pixel
		}
	}
	return &image.Gray{
		Pix:    pixData,
		Rect:   image.Rect(0, 0, f.sizeX, f.sizeY),
		Stride: f.sizeX,
	}
}
