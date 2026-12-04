package machine

import (
	"fmt"
	"image"
	"image/color"
	"strings"
	"sync"
	"testing"
)

func TestFramebufferDrawSpriteBitOrder(t *testing.T) {
	f := NewFramebuffer(64, 32, QuirksCHIP8)
	// The high bit is the leftmost pixel
	if f.DrawSprite(0, 0, []byte{0b10110000}) {
		t.Errorf("unexpected collision on empty display")
	}
	if got, want := f.rowString(0)[:8], "#.##...."; got != want {
		t.Errorf("row 0 = %q, want %q", got, want)
	}
}

func TestFramebufferDrawSpriteTwiceErasesAndCollides(t *testing.T) {
	f := NewFramebuffer(64, 32, QuirksCHIP8)
	sprite := []byte{0xf0, 0x90}
	if f.DrawSprite(4, 2, sprite) {
		t.Errorf("first draw: unexpected collision")
	}
	if !f.DrawSprite(4, 2, sprite) {
		t.Errorf("second draw: expected collision")
	}
	if n := litPixels(f); n != 0 {
		t.Errorf("%d pixels lit after drawing the sprite twice, want 0", n)
	}
}

// Zero bits in a sprite must leave the pixels underneath alone, and 1 bits must
// flip them.
func TestFramebufferDrawSpriteZeroBitsLeavePixelsAlone(t *testing.T) {
	f := NewFramebuffer(64, 32, QuirksCHIP8)
	f.DrawSprite(0, 0, []byte{0xff})
	if !f.DrawSprite(0, 0, []byte{0b10000001}) {
		t.Errorf("expected collision")
	}
	if got, want := f.rowString(0)[:8], ".######."; got != want {
		t.Errorf("row 0 = %q, want %q", got, want)
	}
}

func TestFramebufferDrawSpriteNoCollisionOnAdjacentSprites(t *testing.T) {
	f := NewFramebuffer(64, 32, QuirksCHIP8)
	f.DrawSprite(0, 0, []byte{0xff})
	if f.DrawSprite(8, 0, []byte{0xff}) {
		t.Errorf("unexpected collision for adjacent sprite")
	}
	if f.DrawSprite(0, 1, []byte{0xff}) {
		t.Errorf("unexpected collision for sprite on next row")
	}
}

func TestFramebufferSize(t *testing.T) {
	// Wide, square and tall, so that width and height cannot be swapped
	for _, size := range [][2]int{{64, 32}, {128, 64}, {8, 4}, {4, 8}, {16, 16}} {
		f := NewFramebuffer(size[0], size[1], QuirksCHIP8)
		if w, h := f.Size(); w != size[0] || h != size[1] {
			t.Errorf("Size() = %dx%d, want %dx%d", w, h, size[0], size[1])
		}
	}
}

func TestFramebufferStartsBlank(t *testing.T) {
	f := NewFramebuffer(64, 32, QuirksCHIP8)
	if n := litPixels(f); n != 0 {
		t.Errorf("%d pixels lit on a new display, want 0", n)
	}
}

func TestFramebufferClear(t *testing.T) {
	f := NewFramebuffer(64, 32, QuirksCHIP8)
	f.DrawSprite(0, 0, []byte{0xff, 0xff})
	f.DrawSprite(56, 30, []byte{0xff})
	if litPixels(f) == 0 {
		t.Fatalf("nothing drawn before the clear")
	}
	f.Clear()
	if n := litPixels(f); n != 0 {
		t.Errorf("%d pixels lit after Clear, want 0", n)
	}
	if w, h := f.Size(); w != 64 || h != 32 {
		t.Errorf("Size() after Clear = %dx%d, want 64x32", w, h)
	}
	// Drawing the same sprite again must not collide with what was cleared
	if f.DrawSprite(0, 0, []byte{0xff}) {
		t.Errorf("collision after Clear")
	}
}

// Sprites that exactly touch each corner of the largest display SUPER-CHIP
// needs must land on the right pixels.
func TestFramebufferHiresCorners(t *testing.T) {
	f := NewFramebuffer(128, 64, QuirksCHIP8)
	// 8 wide, 2 tall; the corners of each sprite are lit, so the pixel at the
	// display corner is lit too.
	sprite := []byte{0x81, 0x81}
	f.DrawSprite(0, 0, sprite)
	f.DrawSprite(120, 0, sprite)
	f.DrawSprite(0, 62, sprite)
	f.DrawSprite(120, 62, sprite)
	for _, y := range []int{0, 1, 62, 63} {
		row := f.rowString(y)
		if got, want := row[:8], "#......#"; got != want {
			t.Errorf("row %d left = %q, want %q", y, got, want)
		}
		if got, want := row[120:], "#......#"; got != want {
			t.Errorf("row %d right = %q, want %q", y, got, want)
		}
		if mid := row[8:120]; strings.Contains(mid, "#") {
			t.Errorf("row %d has stray pixels in the middle: %q", y, mid)
		}
	}
	if n := litPixels(f); n != 16 {
		t.Errorf("%d pixels lit, want 16", n)
	}
}

// Pixels that fall past the right or bottom edge are clipped, not wrapped and not
// a panic. The boundary cases matter most: a pixel at x == width (or y == height)
// is already off the display.
func TestFramebufferDrawSpriteClipsAtRightEdge(t *testing.T) {
	for _, size := range [][2]int{{64, 32}, {128, 64}, {8, 4}} {
		w, h := size[0], size[1]
		t.Run(fmt.Sprintf("%dx%d", w, h), func(t *testing.T) {
			f := NewFramebuffer(w, h, QuirksCHIP8)
			var ok bool
			var collided bool

			// Ends exactly on the last column: nothing is clipped
			ok = noPanic(t, "draw ending at last column", func() { f.DrawSprite(w-8, 0, []byte{0xff}) })
			if !ok {
				return
			}
			if got, want := f.rowString(0)[w-8:], "########"; got != want {
				t.Errorf("last 8 columns = %q, want %q", got, want)
			}
			f.Clear()

			// One column too far: the last pixel is off the display
			ok = noPanic(t, "draw one column past the edge", func() { collided = f.DrawSprite(w-7, 0, []byte{0xff}) })
			if !ok {
				return
			}
			if collided {
				t.Errorf("collision reported for a pixel that is off the display")
			}
			if got, want := f.rowString(0)[w-7:], "#######"; got != want {
				t.Errorf("last 7 columns = %q, want %q", got, want)
			}
			if n := litPixels(f); n != 7 {
				t.Errorf("%d pixels lit, want 7 (the 8th must be clipped, not wrapped)", n)
			}
			f.Clear()

			// Only the leftmost pixel is on the display
			if !noPanic(t, "draw with one visible column", func() { f.DrawSprite(w-1, 0, []byte{0xff}) }) {
				return
			}
			if got, want := f.rowString(0)[w-1:], "#"; got != want {
				t.Errorf("last column = %q, want %q", got, want)
			}
			if n := litPixels(f); n != 1 {
				t.Errorf("%d pixels lit, want 1", n)
			}
			f.Clear()

			// Starting exactly at the width: the start position wraps to column 0
			// (the sprite is not clipped away)
			if !noPanic(t, "draw starting at x == width", func() { f.DrawSprite(w, 0, []byte{0xff}) }) {
				return
			}
			if got, want := f.rowString(0)[:8], "########"; got != want {
				t.Errorf("first 8 columns = %q, want %q (start position wraps)", got, want)
			}
			if n := litPixels(f); n != 8 {
				t.Errorf("%d pixels lit, want 8", n)
			}
		})
	}
}

func TestFramebufferDrawSpriteClipsAtBottomEdge(t *testing.T) {
	for _, size := range [][2]int{{64, 32}, {128, 64}, {8, 4}} {
		w, h := size[0], size[1]
		t.Run(fmt.Sprintf("%dx%d", w, h), func(t *testing.T) {
			f := NewFramebuffer(w, h, QuirksCHIP8)
			sprite := []byte{0x80, 0x80, 0x80}

			// Ends exactly on the last row: nothing is clipped
			if !noPanic(t, "draw ending at last row", func() { f.DrawSprite(0, h-3, sprite) }) {
				return
			}
			if n := litPixels(f); n != 3 {
				t.Errorf("%d pixels lit, want 3", n)
			}
			f.Clear()

			// One row too far: the last row is off the display
			var collided bool
			if !noPanic(t, "draw one row past the edge", func() { collided = f.DrawSprite(0, h-2, sprite) }) {
				return
			}
			if collided {
				t.Errorf("collision reported for a row that is off the display")
			}
			if n := litPixels(f); n != 2 {
				t.Errorf("%d pixels lit, want 2 (the 3rd row must be clipped, not wrapped)", n)
			}
			if f.IsSet(0, 0) {
				t.Errorf("clipped row wrapped to the top of the display")
			}
			f.Clear()

			// Starting exactly at the height: the start position wraps to row 0
			if !noPanic(t, "draw starting at y == height", func() { f.DrawSprite(0, h, sprite) }) {
				return
			}
			for y := range 3 {
				if !f.IsSet(0, y) {
					t.Errorf("pixel (0,%d) not lit, want the start position to wrap to row 0", y)
				}
			}
			if n := litPixels(f); n != 3 {
				t.Errorf("%d pixels lit, want 3", n)
			}
		})
	}
}

func TestFramebufferDrawSpriteClipsAtCorner(t *testing.T) {
	f := NewFramebuffer(64, 32, QuirksCHIP8)
	if !noPanic(t, "draw past the corner", func() { f.DrawSprite(60, 30, []byte{0xff, 0xff, 0xff, 0xff}) }) {
		return
	}
	// 4 columns by 2 rows survive
	if n := litPixels(f); n != 8 {
		t.Errorf("%d pixels lit, want 8\n%s", n, f.String())
	}
}

// A collision with a pixel that would be off the display cannot happen, so
// clipped pixels must not influence the collision flag.
func TestFramebufferDrawSpriteClippedPixelsDoNotCollide(t *testing.T) {
	f := NewFramebuffer(64, 32, QuirksCHIP8)
	f.DrawSprite(0, 0, []byte{0xff}) // lit at the left edge, where a wrapped pixel would land
	if !noPanic(t, "draw past the right edge", func() {
		if f.DrawSprite(60, 0, []byte{0xff}) {
			t.Errorf("clipped pixels collided with pixels on the opposite edge")
		}
	}) {
		return
	}
	if got, want := f.rowString(0)[:8], "########"; got != want {
		t.Errorf("left edge was altered by a clipped sprite: %q", got)
	}
}

// The start position wraps around the display (x % width, y % height); only the
// pixels that then run off the right or bottom edge are clipped. Each case lists
// the rectangle that must be lit, which is where the 8x2 sprite lands after
// wrapping, cut off at the display edge.
func TestFramebufferDrawSpriteStartPositionWraps(t *testing.T) {
	tests := []struct {
		x, y           int
		x0, x1, y0, y1 int // lit pixels are exactly [x0,x1) x [y0,y1)
	}{
		{0, 0, 0, 8, 0, 2},
		{64, 0, 0, 8, 0, 2},    // x == width
		{100, 0, 36, 44, 0, 2}, // 100 - 64
		{250, 0, 58, 64, 0, 2}, // 250 - 3*64 = 58, so 2 columns are clipped
		{255, 0, 63, 64, 0, 2}, // 255 - 3*64 = 63, only one column visible
		{0, 32, 0, 8, 0, 2},    // y == height
		{0, 100, 0, 8, 4, 6},   // 100 - 3*32
		{0, 250, 0, 8, 26, 28}, // 250 - 7*32
		{0, 255, 0, 8, 31, 32}, // 255 - 7*32 = 31, second row clipped
		{250, 250, 58, 64, 26, 28},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%d,%d", tt.x, tt.y), func(t *testing.T) {
			f := NewFramebuffer(64, 32, QuirksCHIP8)
			var collided bool
			if !noPanic(t, "draw", func() { collided = f.DrawSprite(tt.x, tt.y, []byte{0xff, 0xff}) }) {
				return
			}
			if collided {
				t.Errorf("collision reported on an empty display")
			}
			for y := range 32 {
				for x := range 64 {
					want := x >= tt.x0 && x < tt.x1 && y >= tt.y0 && y < tt.y1
					if f.IsSet(x, y) != want {
						t.Errorf("pixel (%d,%d) set = %v, want %v\n%s", x, y, !want, want, f.String())
						return
					}
				}
			}
		})
	}
}

// Wrapping must use the width for x and the height for y, whatever the size.
func TestFramebufferDrawSpriteStartPositionWrapsHires(t *testing.T) {
	f := NewFramebuffer(128, 64, QuirksCHIP8)
	f.DrawSprite(130, 66, []byte{0x80}) // wraps to (2, 2)
	if !f.IsSet(2, 2) || litPixels(f) != 1 {
		t.Errorf("want exactly pixel (2,2) lit\n%s", f.String())
	}
	f.Clear()
	f.DrawSprite(100, 40, []byte{0x80}) // already on the display: unchanged
	if !f.IsSet(100, 40) || litPixels(f) != 1 {
		t.Errorf("want exactly pixel (100,40) lit")
	}
}

// A clone has the same size and pixels as the original, whatever the shape.
func TestFramebufferCloneCopiesPixels(t *testing.T) {
	for _, size := range [][2]int{{64, 32}, {4, 8}} {
		w, h := size[0], size[1]
		t.Run(fmt.Sprintf("%dx%d", w, h), func(t *testing.T) {
			f := NewFramebuffer(w, h, QuirksCHIP8)
			f.DrawSprite(0, 0, []byte{0xa0, 0x50})
			f.DrawSprite(w-1, h-1, []byte{0x80})
			var c *Framebuffer
			if !noPanic(t, "Clone", func() { c = f.Clone() }) {
				return
			}
			if cw, ch := c.Size(); cw != w || ch != h {
				t.Errorf("clone is %dx%d, want %dx%d", cw, ch, w, h)
			}
			if got, want := c.String(), f.String(); got != want {
				t.Errorf("clone differs\n--- got ---\n%s--- want ---\n%s", got, want)
			}
		})
	}
}

// Drawing on, or clearing, either copy must not affect the other. This is what
// makes a clone safe to hand to another goroutine.
func TestFramebufferCloneIsIndependent(t *testing.T) {
	f := NewFramebuffer(64, 32, QuirksCHIP8)
	f.DrawSprite(0, 0, []byte{0xff})
	c := f.Clone()

	c.DrawSprite(0, 8, []byte{0xff})
	if n := litPixels(f); n != 8 {
		t.Errorf("drawing on the clone changed the original: %d pixels lit, want 8", n)
	}
	f.Clear()
	if n := litPixels(c); n != 16 {
		t.Errorf("clearing the original changed the clone: %d pixels lit, want 16", n)
	}
	f.DrawSprite(0, 16, []byte{0xff})
	if c.IsSet(0, 16) {
		t.Errorf("drawing on the original changed the clone")
	}
}

// A clone draws sprites the same way as the original: clipped or wrapped, as the
// quirk says. A clone that lost the quirks would wrap (the zero value), so the
// clipping case is the one that can fail.
func TestFramebufferCloneKeepsQuirks(t *testing.T) {
	for _, clip := range []bool{true, false} {
		t.Run(fmt.Sprintf("ClipSprites=%v", clip), func(t *testing.T) {
			q := QuirksCHIP8
			q.ClipSprites = clip
			c := NewFramebuffer(64, 32, q).Clone()
			// 4 columns fit on the screen at (60, 0); the other 4 clip or wrap
			c.DrawSprite(60, 0, []byte{0xff})
			want := 4
			if !clip {
				want = 8
			}
			if n := litPixels(c); n != want {
				t.Errorf("%d pixels lit on the clone, want %d\n%s", n, want, c)
			}
		})
	}
}

// The text format is relied on by the golden files: '#' for lit pixels, '.' for
// unlit ones, one line per row, each (including the last) ending in a newline.
// The shape is not square, so width and height cannot be swapped.
func TestFramebufferString(t *testing.T) {
	f := NewFramebuffer(4, 3, QuirksCHIP8)
	if got, want := f.String(), "....\n....\n....\n"; got != want {
		t.Errorf("blank = %q, want %q", got, want)
	}
	f.DrawSprite(0, 0, []byte{0b1010_0000, 0b0100_0000})
	f.DrawSprite(3, 2, []byte{0x80})
	if got, want := f.String(), "#.#.\n.#..\n...#\n"; got != want {
		t.Errorf("drawn = %q, want %q", got, want)
	}
}

// A single row is as wide as the display, with no newline.
func TestFramebufferRowString(t *testing.T) {
	f := NewFramebuffer(10, 2, QuirksCHIP8)
	f.DrawSprite(0, 1, []byte{0xc0})
	if got, want := f.rowString(1), "##........"; got != want {
		t.Errorf("row 1 = %q, want %q", got, want)
	}
	if got, want := f.rowString(0), ".........."; got != want {
		t.Errorf("row 0 = %q, want %q", got, want)
	}
}

// With ClipSprites off, pixels that run off the right or bottom edge come back at
// the opposite edge, whatever the size. Each case draws a sprite across an edge
// and lists the pixels that must be lit; the sizes include one where the height is
// a power of two, and one where it is not, so that a bit mask cannot stand in for
// the modulo.
func TestFramebufferDrawSpriteWrapsWithoutClipping(t *testing.T) {
	wrap := QuirksCHIP8
	wrap.ClipSprites = false
	for _, size := range [][2]int{{64, 32}, {128, 64}, {16, 16}, {20, 12}} {
		w, h := size[0], size[1]
		t.Run(fmt.Sprintf("%dx%d", w, h), func(t *testing.T) {
			tests := []struct {
				name string
				x, y int
				rows []byte
				lit  [][2]int
			}{
				{"right edge", w - 2, 0, []byte{0x80 | 0x40 | 0x20 | 0x10}, [][2]int{{w - 2, 0}, {w - 1, 0}, {0, 0}, {1, 0}}},
				{"bottom edge", 0, h - 1, []byte{0x80, 0x80, 0x80}, [][2]int{{0, h - 1}, {0, 0}, {0, 1}}},
				{"corner", w - 1, h - 1, []byte{0xc0, 0xc0}, [][2]int{{w - 1, h - 1}, {0, h - 1}, {w - 1, 0}, {0, 0}}},
			}
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					f := NewFramebuffer(w, h, wrap)
					var collided bool
					if !noPanic(t, "draw", func() { collided = f.DrawSprite(tt.x, tt.y, tt.rows) }) {
						return
					}
					if collided {
						t.Errorf("collision reported on an empty framebuffer")
					}
					want := map[[2]int]bool{}
					for _, p := range tt.lit {
						want[p] = true
					}
					if n := litPixels(f); n != len(want) {
						t.Errorf("%d pixels lit, want %d\n%s", n, len(want), f)
					}
					for p := range want {
						if !f.IsSet(p[0], p[1]) {
							t.Errorf("pixel (%d,%d) not lit\n%s", p[0], p[1], f)
						}
					}
				})
			}
		})
	}
}

// A wrapped pixel collides with a lit pixel on the opposite edge, and flips it.
func TestFramebufferDrawSpriteWrappedPixelsCollide(t *testing.T) {
	wrap := QuirksCHIP8
	wrap.ClipSprites = false
	f := NewFramebuffer(64, 32, wrap)
	f.DrawSprite(0, 0, []byte{0x80})
	if !f.DrawSprite(63, 31, []byte{0xc0, 0xc0}) {
		t.Errorf("no collision for a pixel wrapped onto (0,0)")
	}
	if f.IsSet(0, 0) {
		t.Errorf("(0,0) still lit after a wrapped pixel flipped it")
	}
}

// A framebuffer needs at least one pixel in each direction; anything else is
// refused with nil rather than building something that panics on first use.
func TestNewFramebufferRejectsInvalidSizes(t *testing.T) {
	for _, size := range [][2]int{{0, 32}, {64, 0}, {0, 0}, {-1, 32}, {64, -1}, {-64, -32}} {
		if f := NewFramebuffer(size[0], size[1], QuirksCHIP8); f != nil {
			t.Errorf("NewFramebuffer(%d, %d) = %v, want nil", size[0], size[1], f)
		}
	}
}

// The smallest valid framebuffer is a single pixel, and it must work: this is the
// boundary of the check above.
func TestNewFramebufferSmallestSize(t *testing.T) {
	f := NewFramebuffer(1, 1, QuirksCHIP8)
	if f == nil {
		t.Fatalf("NewFramebuffer(1, 1) = nil, want a framebuffer")
	}
	if w, h := f.Size(); w != 1 || h != 1 {
		t.Errorf("Size() = %dx%d, want 1x1", w, h)
	}
	if f.DrawSprite(0, 0, []byte{0x80}) {
		t.Errorf("collision on an empty framebuffer")
	}
	if !f.IsSet(0, 0) || f.String() != "#\n" {
		t.Errorf("pixel not lit: %q", f.String())
	}
	// A second draw erases the pixel and collides
	if !f.DrawSprite(0, 0, []byte{0x80}) || f.IsSet(0, 0) {
		t.Errorf("second draw did not collide and erase")
	}
}

// Image returns the screen as an image of the framebuffer's size, with lit pixels white
// and unlit ones black, so that a frontend can draw it as it is.
func TestFramebufferImage(t *testing.T) {
	f := NewFramebuffer(DefaultFramebufferSizeX, DefaultFramebufferSizeY, QuirksCHIP8)
	f.DrawSprite(3, 2, []byte{0xc0})
	img := f.Image()
	if want := image.Rect(0, 0, DefaultFramebufferSizeX, DefaultFramebufferSizeY); img.Bounds() != want {
		t.Fatalf("bounds = %v, want %v", img.Bounds(), want)
	}
	for y := range DefaultFramebufferSizeY {
		for x := range DefaultFramebufferSizeX {
			want := color.Gray{Y: 0}
			if y == 2 && (x == 3 || x == 4) {
				want = color.Gray{Y: 0xff}
			}
			if got := color.GrayModel.Convert(img.At(x, y)).(color.Gray); got != want {
				t.Errorf("pixel (%d, %d) = %v, want %v", x, y, got, want)
			}
		}
	}
}

// Image is a snapshot: drawing afterwards doesn't change it.
func TestFramebufferImageIsASnapshot(t *testing.T) {
	f := NewFramebuffer(DefaultFramebufferSizeX, DefaultFramebufferSizeY, QuirksCHIP8)
	img := f.Image()
	f.DrawSprite(1, 0, []byte{0x80})
	if c := color.GrayModel.Convert(img.At(1, 0)).(color.Gray); c.Y != 0 {
		t.Errorf("drawing after Image changed the image: pixel (1, 0) = %v", c)
	}
}

// Image follows the framebuffer's own size, not the default one: the bounds, and each
// row's pixels in the right place, for a size that is neither square nor 64x32.
func TestFramebufferImageOtherSize(t *testing.T) {
	const w, h = 10, 3
	f := NewFramebuffer(w, h, QuirksCHIP8)
	// The last pixel of the last row, and the first of the middle row
	f.DrawSprite(w-1, h-1, []byte{0x80})
	f.DrawSprite(0, 1, []byte{0x80})
	img := f.Image()
	if want := image.Rect(0, 0, w, h); img.Bounds() != want {
		t.Fatalf("bounds = %v, want %v", img.Bounds(), want)
	}
	for y := range h {
		for x := range w {
			want := uint8(0)
			if (x == w-1 && y == h-1) || (x == 0 && y == 1) {
				want = 0xff
			}
			if got := color.GrayModel.Convert(img.At(x, y)).(color.Gray).Y; got != want {
				t.Errorf("pixel (%d, %d) = %d, want %d", x, y, got, want)
			}
		}
	}
}

// Image can be taken while the framebuffer is drawn to from another goroutine, as a
// frontend does while the machine runs. (Run with -race.)
func TestFramebufferImageConcurrentWithDraw(t *testing.T) {
	f := NewFramebuffer(DefaultFramebufferSizeX, DefaultFramebufferSizeY, QuirksCHIP8)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := range 1000 {
			f.DrawSprite(i%DefaultFramebufferSizeX, i%DefaultFramebufferSizeY, []byte{0xff})
			if i%100 == 0 {
				f.Clear()
			}
		}
	}()
	for range 1000 {
		f.Image()
	}
	wg.Wait()
}
