package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"math/rand/v2"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agaffney/gremul8/machine"
)

// noWait is the CHIP-8 preset without the display wait, so that a draw shows in the
// frame that runs it. Tests of the wait use the real preset.
var noWait = func() machine.Quirks {
	q := machine.QuirksCHIP8
	q.DisplayWait = false
	return q
}()

// recorder keeps what the runner passes to its callbacks. Run calls them from its own
// goroutine, so it locks.
type recorder struct {
	mu     sync.Mutex
	sounds []bool
	frames []image.Image
}

func (rec *recorder) sound(on bool) {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	rec.sounds = append(rec.sounds, on)
}

func (rec *recorder) display(img image.Image) {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	rec.frames = append(rec.frames, img)
}

func (rec *recorder) frameCount() int {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	return len(rec.frames)
}

func (rec *recorder) lastFrame() image.Image {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.frames) == 0 {
		return nil
	}
	return rec.frames[len(rec.frames)-1]
}

// newRunner returns a runner that reports to a new recorder, with the program loaded.
func newRunner(t *testing.T, rom []byte, opts ...Option) (*Runner, *recorder) {
	t.Helper()
	rec := &recorder{}
	opts = append([]Option{WithSoundFunc(rec.sound), WithDisplayFunc(rec.display)}, opts...)
	r := NewRunner(opts...)
	if err := r.Load(bytes.NewReader(rom)); err != nil {
		t.Fatalf("loading program: %s", err)
	}
	return r, rec
}

func frame(t *testing.T, r *Runner) {
	t.Helper()
	if err := r.Frame(); err != nil {
		t.Fatalf("Frame: %s", err)
	}
}

// isLit reports whether the pixel at (x, y) of a frame is lit: anything but black.
func isLit(img image.Image, x, y int) bool {
	return color.GrayModel.Convert(img.At(x, y)).(color.Gray).Y != 0
}

// sameImage reports whether two frames have the same bounds and the same pixels lit.
func sameImage(a, b image.Image) bool {
	if a.Bounds() != b.Bounds() {
		return false
	}
	r := a.Bounds()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if isLit(a, x, y) != isLit(b, x, y) {
				return false
			}
		}
	}
	return true
}

// lit counts the lit pixels in a frame.
func lit(img image.Image) int {
	n := 0
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if isLit(img, x, y) {
				n++
			}
		}
	}
	return n
}

// drawOnStep returns a program whose n-th instruction draws the font glyph "0" at
// (0, 0), and which then halts. The instructions before it do nothing visible.
func drawOnStep(n int) []byte {
	rom := []byte{0xa0, 0x50} // LD I, font "0"
	for range n - 2 {
		rom = append(rom, 0x61, 0x00) // LD V1, 0
	}
	rom = append(rom, 0xd0, 0x05) // DRW V0, V0, 5
	// JP to itself
	halt := uint16(machine.RomAddress + len(rom))
	return append(rom, 0x10|byte(halt>>8), byte(halt))
}

// ---------------------------------------------------------------------------
// Frame
// ---------------------------------------------------------------------------

// A frame runs exactly the configured number of instructions: a draw that is the
// n-th instruction shows after one frame of n steps, and not after one of n-1.
func TestFrameRunsStepsPerFrame(t *testing.T) {
	for _, n := range []int{2, 5, DefaultStepsPerFrame} {
		rom := drawOnStep(n)
		r, rec := newRunner(t, rom, WithStepsPerFrame(n), WithMachineOpts(machine.WithQuirks(noWait)))
		frame(t, r)
		if got := lit(rec.lastFrame()); got == 0 {
			t.Errorf("%d steps per frame: nothing drawn after one frame, want the draw at step %d", n, n)
		}

		r, rec = newRunner(t, rom, WithStepsPerFrame(n-1), WithMachineOpts(machine.WithQuirks(noWait)))
		frame(t, r)
		if got := lit(rec.lastFrame()); got != 0 {
			t.Errorf("%d steps per frame: %d pixels lit after one frame, want the draw at step %d not to have run", n-1, got, n)
		}
		frame(t, r)
		if got := lit(rec.lastFrame()); got == 0 {
			t.Errorf("%d steps per frame: nothing drawn after two frames", n-1)
		}
	}
}

func TestDefaultStepsPerFrame(t *testing.T) {
	rom := drawOnStep(DefaultStepsPerFrame + 1)
	r, rec := newRunner(t, rom, WithMachineOpts(machine.WithQuirks(noWait)))
	frame(t, r)
	if got := lit(rec.lastFrame()); got != 0 {
		t.Errorf("%d pixels lit after one frame, want the draw at step %d not to have run", got, DefaultStepsPerFrame+1)
	}
	frame(t, r)
	if got := lit(rec.lastFrame()); got == 0 {
		t.Errorf("nothing drawn after two frames")
	}
}

// A steps-per-frame below one is raised to one, so that a frame always makes progress.
func TestStepsPerFrameAtLeastOne(t *testing.T) {
	for _, n := range []int{0, -1} {
		// The draw is the second instruction, so it needs two frames of one step
		r, rec := newRunner(t, drawOnStep(2), WithStepsPerFrame(n), WithMachineOpts(machine.WithQuirks(noWait)))
		frame(t, r)
		if got := lit(rec.lastFrame()); got != 0 {
			t.Errorf("WithStepsPerFrame(%d): %d pixels lit after one frame, want one step per frame", n, got)
		}
		frame(t, r)
		if got := lit(rec.lastFrame()); got == 0 {
			t.Errorf("WithStepsPerFrame(%d): nothing drawn after two frames, want one step per frame", n)
		}
	}
}

// With the display wait (the default quirks), a draw waits for the next frame's tick.
func TestFrameDisplayWait(t *testing.T) {
	r, rec := newRunner(t, drawOnStep(2))
	frame(t, r)
	if got := lit(rec.lastFrame()); got != 0 {
		t.Errorf("%d pixels lit after one frame, want the draw to wait for a tick", got)
	}
	frame(t, r)
	if got := lit(rec.lastFrame()); got == 0 {
		t.Errorf("nothing drawn after two frames, want the next frame's tick to let the draw through")
	}
}

// A frame ticks before it runs its steps. A sound timer set to 1 in the first frame
// is still running when the frame reports; ticking after the steps would already have
// run it down.
func TestFrameTicksBeforeSteps(t *testing.T) {
	r, rec := newRunner(t, []byte{
		0x60, 0x01, // 200: LD V0, 1
		0xf0, 0x18, // 202: LD ST, V0
		0x12, 0x04, // 204: JP 204
	})
	frame(t, r)
	frame(t, r)
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if want := []bool{true, false}; len(rec.sounds) != 2 || rec.sounds[0] != want[0] || rec.sounds[1] != want[1] {
		t.Errorf("sound reports = %v, want %v", rec.sounds, want)
	}
}

// A frame reports the screen as the program left it.
func TestFrameDisplayImage(t *testing.T) {
	r, rec := newRunner(t, drawOnStep(2), WithMachineOpts(machine.WithQuirks(noWait)))
	frame(t, r)
	img := rec.lastFrame()
	if want := image.Rect(0, 0, machine.DefaultFramebufferSizeX, machine.DefaultFramebufferSizeY); img.Bounds() != want {
		t.Fatalf("bounds = %v, want %v", img.Bounds(), want)
	}
	// The glyph "0" in its 4x5 box at (0, 0)
	want := []string{"####", "#..#", "#..#", "#..#", "####"}
	for y, w := range want {
		for x, c := range w {
			if got, want := isLit(img, x, y), c == '#'; got != want {
				t.Errorf("pixel (%d, %d) lit = %v, want %v", x, y, got, want)
			}
		}
	}
	if got := lit(img); got != 14 {
		t.Errorf("%d pixels lit, want 14 (the glyph only)", got)
	}
}

// The image a frame reports belongs to the callback: the next frame doesn't change it.
func TestFrameDisplayImageIsASnapshot(t *testing.T) {
	// The glyph is drawn in the first frame and erased in the second
	rom := []byte{
		0xa0, 0x50, // 200: LD I, font "0"
		0xd0, 0x05, // 202: DRW V0, V0, 5
		0xd0, 0x05, // 204: DRW V0, V0, 5
		0x12, 0x06, // 206: JP 206
	}
	r, rec := newRunner(t, rom, WithStepsPerFrame(2), WithMachineOpts(machine.WithQuirks(noWait)))
	frame(t, r)
	first := rec.lastFrame()
	if got := lit(first); got != 14 {
		t.Fatalf("%d pixels lit after the first frame, want 14", got)
	}
	frame(t, r)
	if got := lit(rec.lastFrame()); got != 0 {
		t.Fatalf("%d pixels lit after the second frame, want 0 (the glyph erased)", got)
	}
	// A buffer reused between frames would have been erased with the screen
	if got := lit(first); got != 14 {
		t.Errorf("%d pixels lit in the first frame's image after the second frame, want 14", got)
	}
}

// Each frame reports whether the sound timer is running. Fx18 sets it to 2 in the
// first frame, and the ticks at the start of the next two frames run it down.
func TestFrameSound(t *testing.T) {
	r, rec := newRunner(t, []byte{
		0x60, 0x02, // 200: LD V0, 2
		0xf0, 0x18, // 202: LD ST, V0
		0x12, 0x04, // 204: JP 204
	})
	for range 4 {
		frame(t, r)
	}
	want := []bool{true, true, false, false}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.sounds) != len(want) {
		t.Fatalf("sound reported %d times, want %d (once a frame)", len(rec.sounds), len(want))
	}
	for i := range want {
		if rec.sounds[i] != want[i] {
			t.Errorf("sound reports = %v, want %v", rec.sounds, want)
			break
		}
	}
}

// A frame without callbacks still runs.
func TestFrameWithoutCallbacks(t *testing.T) {
	r := NewRunner(WithMachineOpts(machine.WithQuirks(noWait)))
	if err := r.Load(bytes.NewReader(drawOnStep(2))); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		frame(t, r)
	}
}

// An instruction that fails stops the frame there and its error is returned: the
// steps before it have run, and those after it haven't.
func TestFrameError(t *testing.T) {
	r, _ := newRunner(t, []byte{
		0x60, 0x05, // 200: LD V0, 5
		0xf0, 0x18, // 202: LD ST, V0 (runs: the sound comes on)
		0x00, 0x00, // 204: not an instruction
		0xa0, 0x50, // 206: LD I, font "0"
		0xd0, 0x05, // 208: DRW V0, V0, 5 (must not run)
	}, WithStepsPerFrame(5), WithMachineOpts(machine.WithQuirks(noWait)))
	wantErrContaining(t, r.Frame(), "unknown instruction")
	if !r.machine.SoundActive() {
		t.Errorf("sound off: the steps before the bad instruction didn't run")
	}
	if n := lit(r.machine.Framebuffer().Image()); n != 0 {
		t.Errorf("%d pixels lit: the steps after the bad instruction ran", n)
	}
}

// ---------------------------------------------------------------------------
// Load and keys
// ---------------------------------------------------------------------------

func TestLoadError(t *testing.T) {
	r := NewRunner()
	big := make([]byte, machine.MemSize)
	if err := r.Load(bytes.NewReader(big)); err == nil {
		t.Errorf("Load of a program larger than memory returned nil")
	}
}

// Loading a program replaces the one that was running, and clears the screen.
func TestLoadReplacesProgram(t *testing.T) {
	r, rec := newRunner(t, drawOnStep(2), WithMachineOpts(machine.WithQuirks(noWait)))
	frame(t, r)
	if lit(rec.lastFrame()) == 0 {
		t.Fatalf("nothing drawn by the first program")
	}
	// JP 200: draws nothing
	if err := r.Load(bytes.NewReader([]byte{0x12, 0x00})); err != nil {
		t.Fatal(err)
	}
	frame(t, r)
	if got := lit(rec.lastFrame()); got != 0 {
		t.Errorf("%d pixels lit after loading a program that draws nothing, want 0", got)
	}
}

// Keys pressed through the runner reach the program.
func TestKeys(t *testing.T) {
	rom := []byte{
		0x60, 0x05, // 200: LD V0, 5
		0xe0, 0x9e, // 202: SKP V0
		0x12, 0x02, // 204: JP 202
		0xa0, 0x50, // 206: LD I, font "0"
		0x61, 0x00, // 208: LD V1, 0
		0xd1, 0x15, // 20A: DRW V1, V1, 5
		0x12, 0x0c, // 20C: JP 20C
	}
	r, rec := newRunner(t, rom, WithMachineOpts(machine.WithQuirks(noWait)))
	frame(t, r)
	if got := lit(rec.lastFrame()); got != 0 {
		t.Fatalf("%d pixels lit before the key was pressed, want 0", got)
	}
	r.KeyDown(5)
	frame(t, r)
	if got := lit(rec.lastFrame()); got == 0 {
		t.Fatalf("nothing drawn after KeyDown(5)")
	}

	// A tap between two frames is held for the next one, so the program sees it
	r, rec = newRunner(t, rom, WithMachineOpts(machine.WithQuirks(noWait)))
	r.KeyDown(5)
	r.KeyUp(5)
	frame(t, r)
	if got := lit(rec.lastFrame()); got == 0 {
		t.Errorf("nothing drawn after KeyDown(5) then KeyUp(5) between frames, want the tap seen")
	}
}

// keyProbe returns a program that keeps the sound on for as long as key k is down, so
// that each frame's sound report says whether the program saw the key down in that
// frame. (Each frame's tick runs the timer down from 1, so a frame in which the key
// is up reports the sound off.) Run it with newProbeRunner, so that every frame starts
// at the top of the loop: otherwise a key check made at the end of one frame could set
// the sound in the next.
func keyProbe(k byte) []byte {
	return []byte{
		0x60, k, // 200: LD V0, k
		0x64, 0x01, // 202: LD V4, 1
		0xe0, 0xa1, // 204: SKNP V0
		0xf4, 0x18, // 206: LD ST, V4 (skipped while the key is up)
		0x12, 0x00, // 208: JP 200
	}
}

// probeStepsPerFrame runs whole passes of keyProbe's loop each frame. A pass is 5
// instructions with the key down and 4 with it up, and the runner changes key state only
// between frames, so a frame of a common multiple of the two always ends between passes.
const probeStepsPerFrame = 20

// newProbeRunner returns a runner with keyProbe(k) loaded, running whole passes of
// its loop each frame.
func newProbeRunner(t *testing.T, k byte) (*Runner, *recorder) {
	t.Helper()
	return newRunner(t, keyProbe(k), WithStepsPerFrame(probeStepsPerFrame))
}

// probeFrames runs n frames and returns what the key probe saw in each: true if the key
// was down.
func probeFrames(t *testing.T, r *Runner, rec *recorder, n int) []bool {
	t.Helper()
	rec.mu.Lock()
	start := len(rec.sounds)
	rec.mu.Unlock()
	for range n {
		frame(t, r)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	return slices.Clone(rec.sounds[start:])
}

func wantProbe(t *testing.T, what string, got, want []bool) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s: key seen down by frame = %v, want %v", what, got, want)
	}
}

// A key held across frames is down in every frame until the frame after its release.
func TestKeyHeldUntilReleased(t *testing.T) {
	r, rec := newProbeRunner(t, 5)
	wantProbe(t, "before the press", probeFrames(t, r, rec, 1), []bool{false})
	r.KeyDown(5)
	wantProbe(t, "while held", probeFrames(t, r, rec, 3), []bool{true, true, true})
	r.KeyUp(5)
	wantProbe(t, "after the release", probeFrames(t, r, rec, 2), []bool{false, false})
}

// A key pressed and released between two frames is down for exactly the next frame.
func TestKeyTapHeldForOneFrame(t *testing.T) {
	r, rec := newProbeRunner(t, 5)
	r.KeyDown(5)
	r.KeyUp(5)
	wantProbe(t, "tap", probeFrames(t, r, rec, 3), []bool{true, false, false})
}

// A release and press again between two frames is too quick to tell from a hold: the
// key reads down throughout, and goes up only after its last release.
func TestKeyQuickRepressIsAHold(t *testing.T) {
	r, rec := newProbeRunner(t, 5)
	r.KeyDown(5)
	r.KeyUp(5)
	r.KeyDown(5)
	wantProbe(t, "down, up, down", probeFrames(t, r, rec, 3), []bool{true, true, true})
	r.KeyUp(5)
	wantProbe(t, "after the release", probeFrames(t, r, rec, 1), []bool{false})
}

// Each key's state is kept apart: a tap of key 6 doesn't delay a press of key 5 made
// after it.
func TestKeysIndependent(t *testing.T) {
	r, rec := newProbeRunner(t, 5)
	r.KeyDown(6)
	r.KeyUp(6)
	r.KeyDown(5)
	wantProbe(t, "key 5 after a tap of key 6", probeFrames(t, r, rec, 2), []bool{true, true})
}

// Repeated KeyDowns of a key that is already down, as a keyboard's auto-repeat sends,
// don't count as new presses: the release still takes effect in the next frame.
func TestKeyRepeatDoesNotDelayRelease(t *testing.T) {
	r, rec := newProbeRunner(t, 5)
	r.KeyDown(5)
	wantProbe(t, "pressed", probeFrames(t, r, rec, 1), []bool{true})
	for range 5 {
		r.KeyDown(5)
	}
	r.KeyUp(5)
	wantProbe(t, "after repeats and a release", probeFrames(t, r, rec, 2), []bool{false, false})
}

// Keys outside the keypad are ignored, and don't reach the key that shares their low
// nibble.
func TestKeyOutOfRangeIgnored(t *testing.T) {
	r, rec := newProbeRunner(t, 0)
	for _, k := range []uint8{0x10, 0x20, 0xff} {
		if !keyNoPanic(t, "KeyDown", func() { r.KeyDown(k) }) || !keyNoPanic(t, "KeyUp", func() { r.KeyUp(k) }) {
			return
		}
	}
	r.KeyDown(0x10)
	wantProbe(t, "key 0 after KeyDown(0x10)", probeFrames(t, r, rec, 2), []bool{false, false})
}

func keyNoPanic(t *testing.T, what string, fn func()) (ok bool) {
	t.Helper()
	defer func() {
		if p := recover(); p != nil {
			t.Errorf("%s panicked: %v", what, p)
			ok = false
		}
	}()
	fn()
	return true
}

// Loading a program drops a tap that the old program hadn't seen yet.
func TestLoadDropsTaps(t *testing.T) {
	r, rec := newProbeRunner(t, 5)
	r.KeyDown(5)
	r.KeyUp(5)
	if err := r.Load(bytes.NewReader(keyProbe(5))); err != nil {
		t.Fatal(err)
	}
	wantProbe(t, "after Load", probeFrames(t, r, rec, 2), []bool{false, false})
}

// A tap between frames completes Fx0A, which needs to see the key down and then up:
// down in the next frame, up in the one after.
func TestKeyTapCompletesWaitForKey(t *testing.T) {
	r, rec := newRunner(t, []byte{
		0xf1, 0x0a, // 200: LD V1, K
		0xf1, 0x29, // 202: LD F, V1
		0x62, 0x00, // 204: LD V2, 0
		0xd2, 0x25, // 206: DRW V2, V2, 5
		0x12, 0x08, // 208: JP 208
	}, WithMachineOpts(machine.WithQuirks(noWait)))
	frame(t, r)
	r.KeyDown(7)
	r.KeyUp(7)
	frame(t, r)
	if got := lit(rec.lastFrame()); got != 0 {
		t.Fatalf("%d pixels lit in the frame the key went down, want 0 (Fx0A waits for the release)", got)
	}
	frame(t, r)
	// The glyph for 7
	want := []string{"####", "...#", "..#.", ".#..", ".#.."}
	img := rec.lastFrame()
	for y, w := range want {
		for x, c := range w {
			if got, want := isLit(img, x, y), c == '#'; got != want {
				t.Fatalf("after the release: pixel (%d, %d) lit = %v, want %v (the glyph for 7)", x, y, got, want)
			}
		}
	}
}

// ---------------------------------------------------------------------------
// Run
// ---------------------------------------------------------------------------

// Run runs frames until the context is done, and then returns its error.
func TestRunUntilCancelled(t *testing.T) {
	r, rec := newRunner(t, drawOnStep(2))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()

	deadline := time.Now().Add(5 * time.Second)
	for rec.frameCount() < 3 {
		if time.Now().After(deadline) {
			cancel()
			t.Fatalf("only %d frames ran in 5s", rec.frameCount())
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Run returned %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("Run did not return after the context was cancelled")
	}
	if lit(rec.lastFrame()) == 0 {
		t.Errorf("nothing drawn after several frames")
	}
}

// Run runs a frame per tick, about 60 a second, and not as fast as it can.
func TestRunIsPaced(t *testing.T) {
	r, rec := newRunner(t, drawOnStep(2))
	const period = 250 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), period)
	defer cancel()
	if err := r.Run(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Run returned %v, want context.DeadlineExceeded", err)
	}
	// 250ms is 15 ticks; allow for a late start and a slow machine, but not for an
	// unpaced loop, which would run thousands, nor for a Run that runs no frames
	n := rec.frameCount()
	if n > 2*int(period/machine.TickDuration) {
		t.Errorf("%d frames in %s, want at most about %d", n, period, int(period/machine.TickDuration))
	}
	if n == 0 {
		t.Errorf("no frames in %s, want about %d", period, int(period/machine.TickDuration))
	}
}

// Run with a nil context runs as with one that is never cancelled, instead of
// panicking. The program fails at once, so that Run returns.
func TestRunNilContext(t *testing.T) {
	r, _ := newRunner(t, []byte{0x00, 0x00})
	done := make(chan error, 1)
	go func() {
		defer func() {
			if p := recover(); p != nil {
				done <- fmt.Errorf("panicked: %v", p)
			}
		}()
		done <- r.Run(nil)
	}()
	select {
	case err := <-done:
		wantErrContaining(t, err, "unknown instruction")
	case <-time.After(5 * time.Second):
		t.Fatalf("Run(nil) did not return after the program failed")
	}
}

// Run stops at the first error and returns it.
func TestRunError(t *testing.T) {
	r, _ := newRunner(t, []byte{0x00, 0x00})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := r.Run(ctx)
	if errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Run ran until the deadline, want it to stop at the bad instruction")
	}
	wantErrContaining(t, err, "unknown instruction")
}

// A callback can press keys on the runner that called it, as a frontend that handles
// input and drawing on one goroutine would, and the program sees them. The key is
// pressed after the first frame's steps, so the program sees it in the second frame.
// (The key methods take only the key lock, which Frame lets go of before it calls out,
// so the deadlock guard protects against a change that makes Frame hold it, or the
// runner's main lock, during the callbacks.)
func TestCallbacksCanUseKeys(t *testing.T) {
	var r *Runner
	rec := &recorder{}
	r = NewRunner(
		WithMachineOpts(machine.WithQuirks(noWait)),
		WithDisplayFunc(func(img image.Image) {
			r.KeyDown(5)
			rec.display(img)
		}),
	)
	if err := r.Load(bytes.NewReader([]byte{
		0x60, 0x05, // 200: LD V0, 5
		0xe0, 0x9e, // 202: SKP V0
		0x12, 0x02, // 204: JP 202
		0xa0, 0x50, // 206: LD I, font "0"
		0x61, 0x00, // 208: LD V1, 0
		0xd1, 0x15, // 20A: DRW V1, V1, 5
		0x12, 0x0c, // 20C: JP 20C
	})); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		done := make(chan error, 1)
		go func() { done <- r.Frame() }()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("Frame: %s", err)
			}
		case <-time.After(5 * time.Second):
			// The frame is stuck for good; its goroutine is left behind
			t.Fatalf("frame %d deadlocked: the callback could not call KeyDown", i+1)
		}
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.frames) != 2 || lit(rec.frames[0]) != 0 || lit(rec.frames[1]) == 0 {
		t.Errorf("want a blank first frame and the glyph in the second, after the key pressed in the callback")
	}
}

// A callback can also load a program, which takes the runner's own lock: the runner
// calls out only once it has let go of it.
func TestCallbacksCanLoad(t *testing.T) {
	var r *Runner
	var loaded atomic.Bool
	r = NewRunner(WithDisplayFunc(func(image.Image) {
		if loaded.CompareAndSwap(false, true) {
			if err := r.Load(bytes.NewReader([]byte{0x12, 0x00})); err != nil {
				t.Errorf("Load: %s", err)
			}
		}
	}))
	// JP 200
	if err := r.Load(bytes.NewReader([]byte{0x12, 0x00})); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- r.Frame() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Frame: %s", err)
		}
	case <-time.After(5 * time.Second):
		// The frame is stuck for good; its goroutine is left behind
		t.Fatalf("Frame deadlocked: a callback could not call Load")
	}
	if !loaded.Load() {
		t.Errorf("the display callback never ran")
	}
}

// The runner is the only thing that ticks its machine: an auto-tick option passed
// through to the machine is overridden. Otherwise the timers would run twice as fast.
func TestRunnerTurnsOffAutoTick(t *testing.T) {
	r, rec := newRunner(t, []byte{
		0x60, 0x02, // 200: LD V0, 2
		0xf0, 0x18, // 202: LD ST, V0
		0x12, 0x04, // 204: JP 204
	}, WithMachineOpts(machine.WithAutoTick(true)))
	// Stops the machine's own ticker, should the override ever fail and leave it running
	t.Cleanup(r.machine.Close)
	frame(t, r) // sets the sound timer to 2
	// Long enough for an auto-ticker to run the timer down several times over
	time.Sleep(10 * machine.TickDuration)
	frame(t, r) // its tick takes the timer to 1
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.sounds) != 2 || !rec.sounds[0] || !rec.sounds[1] {
		t.Errorf("sound reports = %v, want [true true]: only the runner's frames should tick", rec.sounds)
	}
}

// WithMachineOpts keeps its own copy of the options. The runner adds an option of its
// own after them, and that must not land in spare room in the caller's slice.
func TestWithMachineOptsCopiesTheOptions(t *testing.T) {
	var called bool
	marker := func(*machine.Machine) { called = true }
	opts := make([]machine.Option, 1, 4)
	opts[0] = machine.WithQuirks(noWait)
	// The slot just past the options, which an append in place would overwrite
	spare := opts[:2]
	spare[1] = marker
	NewRunner(WithMachineOpts(opts...))
	called = false
	spare[1](machine.New())
	if !called {
		t.Errorf("the caller's slice was written past its length")
	}
}

// A Load never lands in the middle of a frame. The program draws the glyph in a frame's
// second step and then halts, so every frame ends with the glyph on the screen, however
// the loads fall. A load after a frame's first step would leave it blank. (This needs
// more than one CPU to catch a frame that isn't atomic: with GOMAXPROCS=1 the loader is
// almost never scheduled in the middle of a frame. It can't fail falsely either way.)
func TestLoadIsAtomicWithFrames(t *testing.T) {
	rom := drawOnStep(2)
	r, rec := newRunner(t, rom, WithStepsPerFrame(2), WithMachineOpts(machine.WithQuirks(noWait)))
	const frames = 2000
	var stop atomic.Bool
	var wg sync.WaitGroup
	wg.Add(1)
	// Stop the loader however the test ends, so a failure doesn't leave it spinning
	defer func() {
		stop.Store(true)
		wg.Wait()
	}()
	go func() {
		defer wg.Done()
		for !stop.Load() {
			if err := r.Load(bytes.NewReader(rom)); err != nil {
				t.Errorf("Load: %s", err)
				return
			}
		}
	}()
	for range frames {
		frame(t, r)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	for i, img := range rec.frames {
		if got := lit(img); got != 14 {
			t.Fatalf("frame %d of %d: %d pixels lit, want 14: a load landed in the middle of a frame", i+1, frames, got)
		}
	}
}

// Each WithMachineOpts adds to the machine's options, so options from several sources
// all apply. Here the first gives quirks without the display wait (the glyphs show in
// the first frame), and the second a seeded generator (two runners draw the same
// random digits; without the seed, eight digits match by chance once in 2^32 runs).
func TestWithMachineOptsAccumulates(t *testing.T) {
	// Eight random font digits side by side, then halt
	var rom []byte
	for i := range 8 {
		rom = append(rom,
			0xc0, 0x0f, // RND V0, 0f
			0xf0, 0x29, // LD F, V0
			0x61, byte(5*i), // LD V1, 5i
			0x62, 0x00, // LD V2, 0
			0xd1, 0x25, // DRW V1, V2, 5
		)
	}
	halt := uint16(machine.RomAddress + len(rom))
	rom = append(rom, 0x10|byte(halt>>8), byte(halt))

	run := func() image.Image {
		r, rec := newRunner(t, rom, WithStepsPerFrame(len(rom)/2),
			WithMachineOpts(machine.WithQuirks(noWait)),
			WithMachineOpts(machine.WithRng(rand.New(rand.NewPCG(1, 2)))),
		)
		frame(t, r)
		return rec.lastFrame()
	}
	a, b := run(), run()
	if lit(a) == 0 {
		t.Fatalf("nothing drawn in the first frame: the quirks from the first WithMachineOpts were lost")
	}
	if !sameImage(a, b) {
		t.Fatalf("two runners with the same seed drew different digits: the generator from the second WithMachineOpts was lost")
	}
}

// When Run returns, it reports the sound off, so that a frontend doesn't keep beeping
// after the program has stopped: both when it is cancelled and when it fails.
func TestRunTurnsSoundOff(t *testing.T) {
	soundOn := []byte{
		0x60, 0xff, // 200: LD V0, ff
		0xf0, 0x18, // 202: LD ST, V0
	}
	waitForSound := func(rec *recorder) bool {
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			rec.mu.Lock()
			on := len(rec.sounds) > 0 && rec.sounds[len(rec.sounds)-1]
			rec.mu.Unlock()
			if on {
				return true
			}
			time.Sleep(time.Millisecond)
		}
		return false
	}
	lastSound := func(rec *recorder) []bool {
		rec.mu.Lock()
		defer rec.mu.Unlock()
		return slices.Clone(rec.sounds)
	}

	t.Run("cancelled", func(t *testing.T) {
		// JP 204 after the sound is on
		r, rec := newRunner(t, append(slices.Clone(soundOn), 0x12, 0x04))
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- r.Run(ctx) }()
		if !waitForSound(rec) {
			cancel()
			t.Fatalf("the sound never came on")
		}
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("Run did not return after the context was cancelled")
		}
		if sounds := lastSound(rec); sounds[len(sounds)-1] {
			t.Errorf("sound reports = %v, want the last to be off", sounds)
		}
	})

	t.Run("failed", func(t *testing.T) {
		// Two frames with the sound on, then 0000, which is not an instruction
		rom := append(slices.Clone(soundOn), 0x61, 0x00, 0x61, 0x00, 0x00, 0x00)
		r, rec := newRunner(t, rom, WithStepsPerFrame(1))
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := r.Run(ctx); err == nil || errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Run returned %v, want the error from the bad instruction", err)
		}
		sounds := lastSound(rec)
		if !slices.Contains(sounds, true) {
			t.Fatalf("sound reports = %v, want the sound on before the error", sounds)
		}
		if sounds[len(sounds)-1] {
			t.Errorf("sound reports = %v, want the last to be off", sounds)
		}
	})
}

// wantErrContaining fails the test unless err is non-nil and its message contains
// substr, so that a test can't pass because of an unrelated error.
func wantErrContaining(t *testing.T, err error, substr string) {
	t.Helper()
	if err == nil {
		t.Errorf("expected an error containing %q, got nil", substr)
		return
	}
	if !strings.Contains(err.Error(), substr) {
		t.Errorf("error = %q, want it to contain %q", err, substr)
	}
}

// Keys pressed and released from another goroutine while Run runs. Run with -race, to
// check that the key state is shared safely; the program must also see the final state.
func TestKeysConcurrentWithRun(t *testing.T) {
	r, rec := newProbeRunner(t, 5)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()
	var wg sync.WaitGroup
	for k := range uint8(16) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 200 {
				r.KeyDown(k)
				r.KeyUp(k)
			}
		}()
	}
	wg.Wait()
	rec.mu.Lock()
	before := len(rec.sounds)
	rec.mu.Unlock()
	r.KeyDown(5)
	// Wait for two frames in a row that see key 5 down, neither of them the first frame
	// recorded here. That one may have started while the keys were still being hammered,
	// with key 5 held at the time; every later one started after the hammering, when no
	// key was held and a leftover tap shows in at most one frame. So two of those in a row
	// need the final press.
	deadline := time.Now().Add(5 * time.Second)
	for {
		rec.mu.Lock()
		after := rec.sounds[before:]
		n := len(after)
		seen := n >= 3 && after[n-1] && after[n-2]
		rec.mu.Unlock()
		if seen {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			t.Fatalf("the program never saw key 5 held after the concurrent presses")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("Run did not return after the context was cancelled")
	}
}

// Loading a program releases every key, so that the new program starts with none
// down, even one the frontend still has held: it reads up until it is pressed again.
// The KeyUp that follows is harmless, and a new press is seen as usual.
func TestLoadReleasesHeldKeys(t *testing.T) {
	r, rec := newProbeRunner(t, 5)
	r.KeyDown(5)
	wantProbe(t, "held", probeFrames(t, r, rec, 1), []bool{true})
	if err := r.Load(bytes.NewReader(keyProbe(5))); err != nil {
		t.Fatal(err)
	}
	wantProbe(t, "after Load", probeFrames(t, r, rec, 2), []bool{false, false})
	r.KeyUp(5)
	wantProbe(t, "after the release", probeFrames(t, r, rec, 1), []bool{false})
	r.KeyDown(5)
	wantProbe(t, "pressed again", probeFrames(t, r, rec, 2), []bool{true, true})
}

// A KeyDown repeated for a key that was held across a Load, as auto-repeat sends, counts
// as a new press in the new program.
func TestKeyRepeatAfterLoadIsAPress(t *testing.T) {
	r, rec := newProbeRunner(t, 5)
	r.KeyDown(5)
	if err := r.Load(bytes.NewReader(keyProbe(5))); err != nil {
		t.Fatal(err)
	}
	wantProbe(t, "after Load", probeFrames(t, r, rec, 1), []bool{false})
	r.KeyDown(5)
	wantProbe(t, "after a repeat", probeFrames(t, r, rec, 2), []bool{true, true})
}

// A Load that fails leaves the old program running with the keys as they were.
func TestFailedLoadKeepsHeldKeys(t *testing.T) {
	r, rec := newProbeRunner(t, 5)
	r.KeyDown(5)
	wantProbe(t, "held", probeFrames(t, r, rec, 1), []bool{true})
	if err := r.Load(bytes.NewReader(make([]byte, machine.MemSize))); err == nil {
		t.Fatalf("Load of a program larger than memory returned nil")
	}
	wantProbe(t, "still held after the failed Load", probeFrames(t, r, rec, 2), []bool{true, true})
}

// A Load that fails also keeps a tap that hasn't been seen yet: the old program sees it
// in the next frame.
func TestFailedLoadKeepsTaps(t *testing.T) {
	r, rec := newProbeRunner(t, 5)
	wantProbe(t, "before the tap", probeFrames(t, r, rec, 1), []bool{false})
	r.KeyDown(5)
	r.KeyUp(5)
	if err := r.Load(bytes.NewReader(make([]byte, machine.MemSize))); err == nil {
		t.Fatalf("Load of a program larger than memory returned nil")
	}
	wantProbe(t, "tap after the failed Load", probeFrames(t, r, rec, 2), []bool{true, false})
}

// blockingReader blocks every Read until it is released, like a slow download. It
// closes reading when the first Read starts.
type blockingReader struct {
	reading chan struct{}
	release chan struct{}
	once    sync.Once
}

func (b *blockingReader) Read([]byte) (int, error) {
	b.once.Do(func() { close(b.reading) })
	<-b.release
	return 0, io.EOF
}

// KeyDown and KeyUp don't wait for a Load that is still reading its program, so a
// frontend's input handling doesn't stall on a slow reader.
func TestKeysDuringSlowLoad(t *testing.T) {
	r := NewRunner()
	br := &blockingReader{reading: make(chan struct{}), release: make(chan struct{})}
	loaded := make(chan error, 1)
	go func() { loaded <- r.Load(br) }()
	defer func() {
		close(br.release)
		<-loaded
	}()
	select {
	case <-br.reading:
	case <-time.After(5 * time.Second):
		t.Fatalf("Load never started reading its program")
	}
	keys := make(chan struct{})
	go func() {
		r.KeyDown(5)
		r.KeyUp(5)
		close(keys)
	}()
	select {
	case <-keys:
	case <-time.After(5 * time.Second):
		t.Fatalf("KeyDown/KeyUp blocked while Load was reading its program")
	}
}

// KeyDown and KeyUp don't wait for a frame's steps to finish: the runner holds the key
// state only while it hands it to the machine. Otherwise a frontend's input handling
// would stall for every frame. The frame here is sized to run for about half a second;
// the key calls must return quickly, and while it is still running. If the frame ends
// first, it was too short to show anything, and the test tries again with a longer one.
func TestKeysDuringLongFrame(t *testing.T) {
	// How long the key calls may take while a frame runs
	const keyCallLimit = 100 * time.Millisecond
	// The program turns the sound on in its first steps, then loops, so that the sound
	// shows when a frame has got past applying the keys and into its steps
	rom := []byte{
		0x60, 0xff, // 200: LD V0, ff
		0xf0, 0x18, // 202: LD ST, V0
		0x12, 0x04, // 204: JP 204
	}
	// Time a frame of a known length, to size one that takes about half a second
	const calSteps = 1_000_000
	cal, _ := newRunner(t, rom, WithStepsPerFrame(calSteps))
	start := time.Now()
	frame(t, cal)
	steps := int(float64(calSteps) * float64(500*time.Millisecond) / float64(max(time.Since(start), time.Microsecond)))

	// keysDuringFrame runs a frame of the given length and presses a key while it runs.
	// It reports false if the frame ended before the key calls returned.
	keysDuringFrame := func(steps int) bool {
		r, _ := newRunner(t, rom, WithStepsPerFrame(steps))
		done := make(chan error, 1)
		go func() { done <- r.Frame() }()
		finished := false
		defer func() {
			if !finished {
				<-done
			}
		}()
		// Wait until the frame is running its steps
		for !r.machine.SoundActive() {
			select {
			case <-done:
				// Over before it was seen running
				finished = true
				return false
			default:
			}
			runtime.Gosched()
		}
		start := time.Now()
		r.KeyDown(5)
		r.KeyUp(5)
		elapsed := time.Since(start)
		if elapsed >= keyCallLimit {
			t.Errorf("KeyDown/KeyUp took %s during a frame of %d steps, want them not to wait for its steps", elapsed, steps)
			return true
		}
		select {
		case <-done:
			// Quick, but the frame was over by then: too short a frame to tell
			finished = true
			return false
		default:
		}
		return true
	}
	for range 3 {
		if keysDuringFrame(steps) {
			return
		}
		steps *= 4
	}
	t.Fatalf("every frame, up to %d steps, ended before the key calls returned: the frames were too short to tell, or the key calls waited for each frame to end", steps/4)
}
