package machine

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"testing"
)

// Tests that run the quirks test from Timendus' chip8-test-suite, selecting the CHIP-8
// platform. The ROM checks each quirk and shows whether it is on, and whether that
// matches the platform. The golden screen is the published picture of the result for
// CHIP-8 (testdata/5-quirks.txt): every quirk detected as it should be.

const (
	// quirksROMSelect is where the ROM looks for a platform, to skip its menu
	quirksROMSelect = 0x1ff
	// quirksROMCHIP8 selects the CHIP-8 platform
	quirksROMCHIP8 = 1
	// quirksROMTicks is how many timer ticks to run for. The ROM shows its result after
	// about 280 (a few seconds of a real machine) and then leaves it on the screen.
	quirksROMTicks = 600
	// quirksROMSHA256 is the checksum of bin/5-quirks.ch8 in
	// https://github.com/Timendus/chip8-test-suite, so that a copy that has been
	// changed or replaced is noticed
	quirksROMSHA256 = "a22054cc7f304a36bc7513ca744ca109ba040b2886378df8c9f06c9792065e98"
)

// The ROM in testdata is the one the golden screen was made for.
func TestQuirksROMChecksum(t *testing.T) {
	rom, err := os.ReadFile("testdata/5-quirks.ch8")
	if err != nil {
		t.Fatalf("reading ROM: %s", err)
	}
	sum := sha256.Sum256(rom)
	if got := hex.EncodeToString(sum[:]); got != quirksROMSHA256 {
		t.Errorf("sha256 of testdata/5-quirks.ch8 = %s, want %s (the upstream ROM)", got, quirksROMSHA256)
	}
}

// runQuirksROM runs the quirks test on a machine with the given quirks, ticking the
// timers every perTick instructions, and returns the screen at the end.
func runQuirksROM(t *testing.T, q Quirks, perTick int) string {
	t.Helper()
	rom, err := os.ReadFile("testdata/5-quirks.ch8")
	if err != nil {
		t.Fatalf("reading ROM: %s", err)
	}
	m := newMachineWithOpts(t, rom, WithQuirks(q))
	m.mem[quirksROMSelect] = quirksROMCHIP8
	for range quirksROMTicks {
		m.Tick()
		for range perTick {
			step(t, m)
		}
	}
	return m.Framebuffer().String()
}

func wantQuirksScreen(t *testing.T) string {
	t.Helper()
	want, err := os.ReadFile("testdata/5-quirks.txt")
	if err != nil {
		t.Fatalf("reading golden: %s", err)
	}
	return string(want)
}

// The CHIP-8 preset passes every check in the ROM. The result must not depend on how
// many instructions run between ticks, within what the ROM can measure (it reports
// SLOW when a frame has too few).
func TestQuirksROM(t *testing.T) {
	want := wantQuirksScreen(t)
	for _, perTick := range []int{stepsPerTick, 50, 200} {
		t.Run(fmt.Sprintf("%d instructions per tick", perTick), func(t *testing.T) {
			if got := runQuirksROM(t, QuirksCHIP8, perTick); got != want {
				t.Errorf("screen mismatch\n--- got ---\n%s--- want ---\n%s", got, want)
			}
		})
	}
}

// quirksROMBlockRows is the height of a quirk's result on the ROM's screen, and
// quirksROMBlockStride the distance between two of them (a blank row follows each).
const (
	quirksROMBlockRows   = 4
	quirksROMBlockStride = 5
)

// Each quirk, set the wrong way, changes the ROM's result for that quirk and nothing
// else. Otherwise the test above would pass whatever the machine did for that quirk,
// and a run that crashed or never finished would count as noticing it.
func TestQuirksROMNoticesEachQuirk(t *testing.T) {
	want := strings.Split(wantQuirksScreen(t), "\n")
	// In the order that the ROM lists them, from the top of the screen
	flips := []struct {
		name string
		flip func(q *Quirks)
	}{
		{"ResetVFBitwise", func(q *Quirks) { q.ResetVFBitwise = !q.ResetVFBitwise }},
		{"IncrementI", func(q *Quirks) { q.IncrementI = !q.IncrementI }},
		{"DisplayWait", func(q *Quirks) { q.DisplayWait = !q.DisplayWait }},
		{"ClipSprites", func(q *Quirks) { q.ClipSprites = !q.ClipSprites }},
		{"ShiftSetVxVy", func(q *Quirks) { q.ShiftSetVxVy = !q.ShiftSetVxVy }},
		{"JumpTopNibbleVx", func(q *Quirks) { q.JumpTopNibbleVx = !q.JumpTopNibbleVx }},
	}
	for i, tt := range flips {
		t.Run(tt.name, func(t *testing.T) {
			q := QuirksCHIP8
			tt.flip(&q)
			got := strings.Split(runQuirksROM(t, q, stepsPerTick), "\n")
			if len(got) != len(want) {
				t.Fatalf("screen has %d rows, want %d", len(got), len(want))
			}
			first := 1 + i*quirksROMBlockStride
			changed := 0
			for row := range want {
				if got[row] == want[row] {
					continue
				}
				changed++
				if row < first || row >= first+quirksROMBlockRows {
					t.Errorf("row %d changed, outside the result for %s (rows %d-%d)", row, tt.name, first, first+quirksROMBlockRows-1)
				}
			}
			if changed == 0 {
				t.Errorf("the screen is the same with %s flipped, so the ROM doesn't check it", tt.name)
			}
		})
	}
}
