package machine

import (
	"bytes"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Tests for the delay and sound timers and for ticking. The FX07,
// FX15 and FX18 opcodes themselves are tested in opcode_test.go.

// timers returns the timer values, taking the machine's lock so that it is safe
// to call while another goroutine ticks or steps the machine.
func timers(m *Machine) (delay, sound uint8) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.delayTimer, m.soundTimer
}

func setTimers(m *Machine, delay, sound uint8) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.delayTimer, m.soundTimer = delay, sound
}

// newMachineWithOpts is newMachineWithROM, with options for the machine. A
// WithQuirks among them replaces testQuirks.
func newMachineWithOpts(t *testing.T, rom []byte, opts ...Option) *Machine {
	t.Helper()
	m := New(append([]Option{WithQuirks(testQuirks)}, opts...)...)
	if err := m.Load(bytes.NewReader(rom)); err != nil {
		t.Fatalf("loading program: %s", err)
	}
	return m
}

func wantTimers(t *testing.T, m *Machine, wantDelay, wantSound uint8) {
	t.Helper()
	if d, s := timers(m); d != wantDelay || s != wantSound {
		t.Errorf("timers (delay, sound) = (%d, %d), want (%d, %d)", d, s, wantDelay, wantSound)
	}
}

// ---------------------------------------------------------------------------
// Tick
// ---------------------------------------------------------------------------

func TestTickDecrementsBothTimers(t *testing.T) {
	m := New()
	setTimers(m, 5, 3)
	m.Tick()
	wantTimers(t, m, 4, 2)
	m.Tick()
	wantTimers(t, m, 3, 1)
}

// A timer that is already zero stays at zero. It must not wrap round to 255 and
// start counting down again, which would make a ROM that waits on the timer hang
// and make the sound play forever.
func TestTickStopsAtZero(t *testing.T) {
	m := New()
	setTimers(m, 0, 0)
	for range 3 {
		m.Tick()
		wantTimers(t, m, 0, 0)
	}
}

func TestTickCountsDownToZeroAndStops(t *testing.T) {
	m := New()
	setTimers(m, 3, 3)
	for range 3 {
		m.Tick()
	}
	wantTimers(t, m, 0, 0)
	m.Tick()
	wantTimers(t, m, 0, 0)
}

// Each timer is independent: one running out must not affect the other.
func TestTickTimersAreIndependent(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		delay, sound         uint8
		wantDelay, wantSound uint8
	}{
		{"only delay running", 4, 0, 3, 0},
		{"only sound running", 0, 4, 0, 3},
		{"delay about to expire", 1, 5, 0, 4},
		{"sound about to expire", 5, 1, 4, 0},
		{"full values", 255, 255, 254, 254},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := New()
			setTimers(m, tc.delay, tc.sound)
			m.Tick()
			wantTimers(t, m, tc.wantDelay, tc.wantSound)
		})
	}
}

func TestTickDoesNotTouchOtherState(t *testing.T) {
	m := newMachineWithROM(t, []byte{0xa3, 0x45})
	for i := range m.regV {
		m.regV[i] = uint8(i + 1)
	}
	step(t, m) // LD I, 0x345
	setTimers(m, 9, 9)
	regs, i, pc, sp, mem := m.regV, m.regI, m.pc, m.sp, m.mem
	m.Tick()
	if m.regV != regs || m.regI != i || m.pc != pc || m.sp != sp || m.mem != mem {
		t.Errorf("Tick changed registers, I, pc, sp or memory")
	}
}

// A program that sets the delay timer and reads it back after some ticks sees the
// count go down.
func TestTimerCountdownSeenByProgram(t *testing.T) {
	m := newMachineWithROM(t, []byte{
		0x60, 0x05, // LD V0, 5
		0xf0, 0x15, // LD DT, V0
		0xf1, 0x07, // LD V1, DT
	})
	step(t, m)
	step(t, m)
	m.Tick()
	m.Tick()
	step(t, m)
	if m.regV[1] != 3 {
		t.Errorf("V1 = %d, want 3 (5 minus two ticks)", m.regV[1])
	}
}

// ---------------------------------------------------------------------------
// Reset
// ---------------------------------------------------------------------------

func TestTimersStartAtZero(t *testing.T) {
	wantTimers(t, New(), 0, 0)
}

func TestLoadClearsTimers(t *testing.T) {
	m := New()
	setTimers(m, 200, 100)
	if err := m.Load(bytes.NewReader([]byte{0x12, 0x00})); err != nil {
		t.Fatal(err)
	}
	wantTimers(t, m, 0, 0)
}

// ---------------------------------------------------------------------------
// Tick rate, reset and Load
// ---------------------------------------------------------------------------

// CHIP-8's timers count down at 60Hz.
func TestTickDurationIsSixtyHertz(t *testing.T) {
	if TickDuration < 16*time.Millisecond || TickDuration > 17*time.Millisecond {
		t.Errorf("TickDuration = %s, want about 16.7ms (1/60 s)", TickDuration)
	}
}

// Setting both timers to their maximum from a program, so the tests below are
// going through the same path a ROM would.
var setBothTimersMax = []byte{
	0x60, 0xff, // LD V0, 0xff
	0xf0, 0x15, // LD DT, V0
	0xf0, 0x18, // LD ST, V0
}

// The timers count down only when the machine is ticked: nothing ticks them in the
// background.
func TestTimersDoNotTickOnTheirOwn(t *testing.T) {
	m := newMachineWithOpts(t, setBothTimersMax)
	for range 3 {
		step(t, m)
	}
	time.Sleep(3 * TickDuration)
	wantTimers(t, m, 0xff, 0xff)
}

// A machine that has just been created is already reset: font in memory, pc at
// the start of the program area, display clear.
func TestNewMachineIsReset(t *testing.T) {
	m := New()
	if m.pc != RomAddress {
		t.Errorf("pc = %03x, want %03x", m.pc, RomAddress)
	}
	if !fontIntact(m) {
		t.Errorf("built-in font is not in memory")
	}
	wantTimers(t, m, 0, 0)
}

// Load must be atomic with respect to Step: a Step on another goroutine may see
// the old program or the new one, but never the zeroed memory in between. The
// program here is a jump to itself, so a Step that sees zeroed memory fails with
// "unknown instruction: 0000". Run this under -race as well.
func TestLoadIsAtomicWithStep(t *testing.T) {
	rom := []byte{0x12, 0x00} // 0x200: JP 0x200
	m := newMachineWithOpts(t, rom)

	var done atomic.Bool
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer done.Store(true)
		for range 3000 {
			if err := m.Load(bytes.NewReader(rom)); err != nil {
				t.Errorf("Load: %s", err)
				return
			}
		}
	}()

	var stepErr error
	steps := 0
	for !done.Load() {
		if err := m.Step(); err != nil {
			stepErr = err
			break
		}
		steps++
	}
	done.Store(true)
	wg.Wait()
	if stepErr != nil {
		t.Errorf("Step failed during a concurrent Load (after %d steps): %s", steps, stepErr)
	}
}

// Steps, Loads and ticks all run on different goroutines here. Under -race this
// catches unsynchronised access to the timers. Each round runs the program until the
// timers have been seen to count down, so that ticks really did land between steps,
// and then checks that a Load leaves both timers cleared.
func TestTickConcurrentWithStepAndLoad(t *testing.T) {
	rom := []byte{
		0x60, 0xff, // 200: LD V0, 0xff
		0xf0, 0x15, // 202: LD DT, V0
		0xf0, 0x18, // 204: LD ST, V0
		0xf1, 0x07, // 206: LD V1, DT
		0x12, 0x06, // 208: JP 0x206
	}
	m := newMachineWithOpts(t, rom)
	var stop atomic.Bool
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for !stop.Load() {
			m.Tick()
			runtime.Gosched()
		}
	}()
	defer func() {
		stop.Store(true)
		wg.Wait()
	}()
	for round := range 3 {
		// Step until both timers, set to 0xff by the program, have been ticked down but
		// are still well clear of 0. At 0, the check after the Load would pass whatever
		// Load did, and a tick can still land between this check and the Load, so a
		// timer that gets too low first is set back to 0xff and the round goes on.
		const margin = 16
		deadline := time.Now().Add(5 * time.Second)
		for steps := 0; ; steps++ {
			step(t, m)
			if d, s := timers(m); steps >= 3 && d < 0xff && s < 0xff {
				if d > margin && s > margin {
					break
				}
				setTimers(m, 0xff, 0xff)
			}
			if time.Now().After(deadline) {
				d, s := timers(m)
				t.Fatalf("round %d: the timers never settled between %d and 0xff while the program ran (delay %d, sound %d)",
					round+1, margin, d, s)
			}
			runtime.Gosched()
		}
		if err := m.Load(bytes.NewReader(rom)); err != nil {
			t.Fatal(err)
		}
		// A tick between the Load and this check can't change timers that are at 0
		wantTimers(t, m, 0, 0)
	}
}

// SoundActive reports whether the sound timer is running: from when Fx18 sets it to
// a non-zero value until ticks run it down to zero.
func TestSoundActive(t *testing.T) {
	m := newMachineWithROM(t, []byte{
		0x60, 0x02, // LD V0, 2
		0xf0, 0x18, // LD ST, V0
		0x61, 0x00, // LD V1, 0
		0xf1, 0x18, // LD ST, V1
	})
	if m.SoundActive() {
		t.Errorf("sound active on a new machine")
	}
	step(t, m)
	step(t, m)
	if !m.SoundActive() {
		t.Errorf("sound not active after LD ST, 2")
	}
	m.Tick()
	if !m.SoundActive() {
		t.Errorf("sound not active after one tick of two")
	}
	m.Tick()
	if m.SoundActive() {
		t.Errorf("sound active after the timer ran down")
	}
	// Setting it to zero turns it off at once
	if err := m.Load(bytes.NewReader([]byte{0x60, 0x02, 0xf0, 0x18, 0x61, 0x00, 0xf1, 0x18})); err != nil {
		t.Fatal(err)
	}
	for range 4 {
		step(t, m)
	}
	if m.SoundActive() {
		t.Errorf("sound active after LD ST, 0")
	}
}

// SoundActive can be called while the machine runs and ticks on other goroutines.
// (Run with -race.)
func TestSoundActiveConcurrent(t *testing.T) {
	// LD V0, ff; LD ST, V0; JP 200
	m := newMachineWithROM(t, []byte{0x60, 0xff, 0xf0, 0x18, 0x12, 0x00})
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for range 1000 {
			if err := m.Step(); err != nil {
				t.Errorf("Step: %s", err)
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		for range 1000 {
			m.Tick()
		}
	}()
	for range 1000 {
		m.SoundActive()
	}
	wg.Wait()
}
