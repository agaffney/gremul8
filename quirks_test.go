package gremul8

import (
	"bytes"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Tests for the quirks config: the preset, the option, and each quirk's effect on
// the opcodes it covers. Every quirk is tested both on and off, and with the other
// quirks all on and all off, so that a quirk can't depend on or leak into another.

// quirksWith returns a Quirks with every quirk set to others, and then set(q)
// applied to it. (If a quirk is added to Quirks, add it here too.)
func quirksWith(others bool, set func(q *Quirks)) Quirks {
	q := Quirks{
		ResetVFBitwise:  others,
		IncrementI:      others,
		JumpTopNibbleVx: others,
		ShiftSetVxVy:    others,
		ClipSprites:     others,
		DisplayWait:     others,
	}
	if set != nil {
		set(&q)
	}
	return q
}

// eachQuirkConfig runs fn for the quirk being on and off, with the other quirks
// all on and all off.
func eachQuirkConfig(t *testing.T, set func(q *Quirks, on bool), fn func(t *testing.T, q Quirks, on bool)) {
	t.Helper()
	for _, on := range []bool{true, false} {
		for _, others := range []bool{true, false} {
			q := quirksWith(others, func(q *Quirks) { set(q, on) })
			t.Run(fmt.Sprintf("quirk=%v others=%v", on, others), func(t *testing.T) {
				fn(t, q, on)
			})
		}
	}
}

// ---------------------------------------------------------------------------
// The option and the preset
// ---------------------------------------------------------------------------

// The CHIP-8 preset is the original COSMAC VIP behaviour for the six quirks that
// exist so far.
func TestQuirksCHIP8Preset(t *testing.T) {
	want := Quirks{
		ResetVFBitwise:  true,  // 8xy1-3 reset VF
		IncrementI:      true,  // Fx55/Fx65 leave I incremented
		JumpTopNibbleVx: false, // Bnnn adds V0
		ShiftSetVxVy:    true,  // 8xy6/8xyE shift Vy into Vx
		ClipSprites:     true,  // sprites are clipped at the screen edge instead of wrapping
		DisplayWait:     true,  // Dxyn waits for the next timer tick
	}
	if QuirksCHIP8 != want {
		t.Errorf("QuirksCHIP8 = %+v, want %+v", QuirksCHIP8, want)
	}
}

func TestDefaultQuirksAreCHIP8(t *testing.T) {
	if m := NewMachine(); m.quirks != QuirksCHIP8 {
		t.Errorf("default quirks = %+v, want QuirksCHIP8", m.quirks)
	}
}

func TestWithQuirksReplacesTheDefault(t *testing.T) {
	q := quirksWith(false, nil)
	if m := NewMachine(WithQuirks(q)); m.quirks != q {
		t.Errorf("quirks = %+v, want %+v", m.quirks, q)
	}
	q = quirksWith(true, func(q *Quirks) { q.IncrementI = false })
	if m := NewMachine(WithQuirks(q)); m.quirks != q {
		t.Errorf("quirks = %+v, want %+v", m.quirks, q)
	}
}

// The last option wins, and WithQuirks doesn't disturb the other options.
func TestWithQuirksAmongOtherOptions(t *testing.T) {
	a, b := quirksWith(true, nil), quirksWith(false, nil)
	if m := NewMachine(WithQuirks(a), WithQuirks(b)); m.quirks != b {
		t.Errorf("quirks = %+v, want the later option's %+v", m.quirks, b)
	}
	m := NewMachine(WithAutoTick(true), WithQuirks(b), WithAutoTick(false))
	defer m.Close()
	if m.quirks != b || m.autoTick {
		t.Errorf("quirks = %+v, autoTick = %v, want %+v, false", m.quirks, m.autoTick, b)
	}
}

// Loading a program resets the machine, but the quirks belong to the machine's
// configuration and must survive it.
func TestQuirksSurviveLoad(t *testing.T) {
	q := quirksWith(false, func(q *Quirks) { q.JumpTopNibbleVx = true })
	// JP 0x200, a harmless program
	m := newMachineWithOpts(t, []byte{0x12, 0x00}, WithQuirks(q))
	// Twice, in case only the first Load kept the quirks
	for range 2 {
		if err := m.Load(bytes.NewReader([]byte{0x12, 0x00})); err != nil {
			t.Fatal(err)
		}
		if m.quirks != q {
			t.Fatalf("quirks = %+v after Load, want %+v", m.quirks, q)
		}
	}
}

// ---------------------------------------------------------------------------
// ResetVFBitwise: 8xy1, 8xy2 and 8xy3
// ---------------------------------------------------------------------------

var bitwiseOps = []struct {
	name string
	low  byte // low nibble of the opcode
	fn   func(x, y uint8) uint8
}{
	{"8xy1 or", 0x1, func(x, y uint8) uint8 { return x | y }},
	{"8xy2 and", 0x2, func(x, y uint8) uint8 { return x & y }},
	{"8xy3 xor", 0x3, func(x, y uint8) uint8 { return x ^ y }},
}

func TestQuirkResetVFBitwise(t *testing.T) {
	setQ := func(q *Quirks, on bool) { q.ResetVFBitwise = on }
	for _, op := range bitwiseOps {
		t.Run(op.name, func(t *testing.T) {
			// VF before: zero, one and an arbitrary value
			for _, vfBefore := range []uint8{0x00, 0x01, 0xab} {
				eachQuirkConfig(t, setQ, func(t *testing.T, q Quirks, on bool) {
					m := newMachineWithOpts(t, []byte{0x83, 0x40 | op.low}, WithQuirks(q)) // V3 op= V4
					// Operands for which or, and and xor all give different non-zero results
					m.regV[3], m.regV[4], m.regV[0xf] = 0xf0, 0x3c, vfBefore
					step(t, m)
					if want := op.fn(0xf0, 0x3c); m.regV[3] != want {
						t.Errorf("V3 = %02x, want %02x", m.regV[3], want)
					}
					if m.regV[4] != 0x3c {
						t.Errorf("V4 = %02x, want 3c (unchanged)", m.regV[4])
					}
					wantVF := vfBefore
					if on {
						wantVF = 0
					}
					if m.regV[0xf] != wantVF {
						t.Errorf("VF = %02x (was %02x), want %02x", m.regV[0xf], vfBefore, wantVF)
					}
				})
			}
		})
	}
}

// When VF is itself an operand, the reset still happens last and wins.
func TestQuirkResetVFBitwiseWithVFOperand(t *testing.T) {
	setQ := func(q *Quirks, on bool) { q.ResetVFBitwise = on }
	for _, op := range bitwiseOps {
		t.Run(op.name+" VF as X", func(t *testing.T) {
			eachQuirkConfig(t, setQ, func(t *testing.T, q Quirks, on bool) {
				m := newMachineWithOpts(t, []byte{0x8f, 0x40 | op.low}, WithQuirks(q)) // VF op= V4
				// The same operands, so the result is non-zero unless VF is reset
				m.regV[0xf], m.regV[4] = 0xf0, 0x3c
				step(t, m)
				want := op.fn(0xf0, 0x3c)
				if on {
					want = 0
				}
				if m.regV[0xf] != want {
					t.Errorf("VF = %02x, want %02x", m.regV[0xf], want)
				}
			})
		})
		t.Run(op.name+" VF as Y", func(t *testing.T) {
			eachQuirkConfig(t, setQ, func(t *testing.T, q Quirks, on bool) {
				m := newMachineWithOpts(t, []byte{0x83, 0xf0 | op.low}, WithQuirks(q)) // V3 op= VF
				// A non-zero VF, so reading it after the reset would give a different result
				m.regV[3], m.regV[0xf] = 0x0f, 0x33
				step(t, m)
				if want := op.fn(0x0f, 0x33); m.regV[3] != want {
					t.Errorf("V3 = %02x, want %02x (VF must be read before it is reset)", m.regV[3], want)
				}
				wantVF := uint8(0x33)
				if on {
					wantVF = 0
				}
				if m.regV[0xf] != wantVF {
					t.Errorf("VF = %02x, want %02x", m.regV[0xf], wantVF)
				}
			})
		})
	}
}

// The quirk covers only 8xy1-3. The other 8xy opcodes that don't set VF
// themselves must leave it alone.
func TestQuirkResetVFBitwiseLeavesOtherOpcodesAlone(t *testing.T) {
	eachQuirkConfig(t, func(q *Quirks, on bool) { q.ResetVFBitwise = on }, func(t *testing.T, q Quirks, _ bool) {
		m := newMachineWithOpts(t, []byte{
			0x83, 0x40, // LD V3, V4
			0x73, 0x01, // ADD V3, 1
			0x63, 0x07, // LD V3, 7
		}, WithQuirks(q))
		// VF = ab is easy to tell from 0
		m.regV[4], m.regV[0xf] = 0x55, 0xab
		for range 3 {
			step(t, m)
		}
		if m.regV[0xf] != 0xab {
			t.Errorf("VF = %02x, want ab: 8xy0, 7xnn and 6xnn must not touch it", m.regV[0xf])
		}
	})
}

// ---------------------------------------------------------------------------
// IncrementI: Fx55 and Fx65
// ---------------------------------------------------------------------------

func TestQuirkIncrementI(t *testing.T) {
	setQ := func(q *Quirks, on bool) { q.IncrementI = on }
	// Scratch address clear of the font, the program and the stack
	const start = 0x300
	// x = 0 (one register) up to 15 (all of them)
	for _, x := range []byte{0, 1, 5, 0xe, 0xf} {
		t.Run(fmt.Sprintf("Fx55 x=%X", x), func(t *testing.T) {
			eachQuirkConfig(t, setQ, func(t *testing.T, q Quirks, on bool) {
				m := newMachineWithOpts(t, []byte{0xf0 | x, 0x55}, WithQuirks(q))
				for i := range m.regV {
					// A different value in every register
					m.regV[i] = 0x10 + uint8(i)
				}
				m.regI = start
				step(t, m)
				// Check all 16 bytes, so that those past x are seen to be untouched
				for i := range 16 {
					want := byte(0)
					if i <= int(x) {
						want = 0x10 + byte(i)
					}
					if m.mem[start+i] != want {
						t.Errorf("mem[%03x] = %02x, want %02x", start+i, m.mem[start+i], want)
					}
				}
				wantI := uint16(start)
				if on {
					wantI += uint16(x) + 1
				}
				if m.regI != wantI {
					t.Errorf("I = %03x, want %03x", m.regI, wantI)
				}
			})
		})
		t.Run(fmt.Sprintf("Fx65 x=%X", x), func(t *testing.T) {
			eachQuirkConfig(t, setQ, func(t *testing.T, q Quirks, on bool) {
				m := newMachineWithOpts(t, []byte{0xf0 | x, 0x65}, WithQuirks(q))
				// A different byte at each address
				for i := range 16 {
					m.mem[start+i] = 0x40 + byte(i)
				}
				for i := range m.regV {
					// A marker value, so registers past x are seen to be untouched
					m.regV[i] = 0xee
				}
				m.regI = start
				step(t, m)
				// Check all 16 registers, so that those past x are seen to be untouched
				for i := range 16 {
					want := byte(0xee)
					if i <= int(x) {
						want = 0x40 + byte(i)
					}
					if m.regV[i] != want {
						t.Errorf("V%X = %02x, want %02x", i, m.regV[i], want)
					}
				}
				wantI := uint16(start)
				if on {
					wantI += uint16(x) + 1
				}
				if m.regI != wantI {
					t.Errorf("I = %03x, want %03x", m.regI, wantI)
				}
			})
		})
	}
}

// With the quirk on, a save followed by a load carries on through memory, as
// programs written for the VIP rely on; with it off, they use the same bytes.
func TestQuirkIncrementIConsecutiveBlocks(t *testing.T) {
	for _, on := range []bool{true, false} {
		t.Run(fmt.Sprint(on), func(t *testing.T) {
			q := quirksWith(false, func(q *Quirks) { q.IncrementI = on })
			m := newMachineWithOpts(t, []byte{
				0xf3, 0x55, // LD [I], V0-V3
				0xf3, 0x55, // LD [I], V0-V3 again
			}, WithQuirks(q))
			m.regV[0], m.regV[1], m.regV[2], m.regV[3] = 1, 2, 3, 4
			m.regI = 0x300
			step(t, m)
			m.regV[0], m.regV[1], m.regV[2], m.regV[3] = 5, 6, 7, 8
			step(t, m)
			// Only the two four-byte blocks at 0x300 matter
			var want [8]byte
			if on {
				want = [8]byte{1, 2, 3, 4, 5, 6, 7, 8} // the second block follows the first
			} else {
				want = [8]byte{5, 6, 7, 8, 0, 0, 0, 0} // the second block overwrites it
			}
			if got := [8]byte(m.mem[0x300:0x308]); got != want {
				t.Errorf("memory = %v, want %v", got, want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// ShiftSetVxVy: 8xy6 and 8xyE
// ---------------------------------------------------------------------------

func TestQuirkShift(t *testing.T) {
	setQ := func(q *Quirks, on bool) { q.ShiftSetVxVy = on }
	for _, tc := range []struct {
		name        string
		low         byte
		vx, vy      uint8
		wantVxOn    uint8 // shifting Vy
		wantFlagOn  uint8
		wantVxOff   uint8 // shifting Vx in place
		wantFlagOff uint8
	}{
		// Vx has its lowest and highest bits set, Vy has neither, so the two
		// readings of the opcode disagree on both the result and VF.
		{"8xy6 flag only in Vx", 0x6, 0x81, 0x02, 0x01, 0, 0x40, 1},
		// ...and the other way round.
		{"8xy6 flag only in Vy", 0x6, 0x02, 0x81, 0x40, 1, 0x01, 0},
		{"8xyE flag only in Vx", 0xe, 0x81, 0x02, 0x04, 0, 0x02, 1},
		{"8xyE flag only in Vy", 0xe, 0x02, 0x81, 0x02, 1, 0x04, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eachQuirkConfig(t, setQ, func(t *testing.T, q Quirks, on bool) {
				m := newMachineWithOpts(t, []byte{0x83, 0x40 | tc.low}, WithQuirks(q)) // shift V3, V4
				m.regV[3], m.regV[4] = tc.vx, tc.vy
				step(t, m)
				wantVx, wantFlag := tc.wantVxOff, tc.wantFlagOff
				if on {
					wantVx, wantFlag = tc.wantVxOn, tc.wantFlagOn
				}
				if m.regV[3] != wantVx {
					t.Errorf("V3 = %02x, want %02x", m.regV[3], wantVx)
				}
				if m.regV[0xf] != wantFlag {
					t.Errorf("VF = %d, want %d", m.regV[0xf], wantFlag)
				}
				if m.regV[4] != tc.vy {
					t.Errorf("V4 = %02x, want %02x: Vy must not change", m.regV[4], tc.vy)
				}
			})
		})
	}
}

// With X equal to Y the two readings are the same.
func TestQuirkShiftSameRegister(t *testing.T) {
	eachQuirkConfig(t, func(q *Quirks, on bool) { q.ShiftSetVxVy = on }, func(t *testing.T, q Quirks, _ bool) {
		// SHR V3, V3 then SHL V4, V4: X equal to Y
		m := newMachineWithOpts(t, []byte{0x83, 0x36, 0x84, 0x4e}, WithQuirks(q))
		// 05 >> 1 = 02 with a 1 shifted out; 81 << 1 = 02 with a 1 shifted out
		m.regV[3], m.regV[4] = 0x05, 0x81
		step(t, m)
		if m.regV[3] != 0x02 || m.regV[0xf] != 1 {
			t.Errorf("8336: V3 = %02x, VF = %d, want 02, 1", m.regV[3], m.regV[0xf])
		}
		step(t, m)
		if m.regV[4] != 0x02 || m.regV[0xf] != 1 {
			t.Errorf("844E: V4 = %02x, VF = %d, want 02, 1", m.regV[4], m.regV[0xf])
		}
	})
}

// When VF is the destination, the flag is written last and wins over the shifted
// value; and the flag comes from whichever register was shifted.
func TestQuirkShiftIntoVF(t *testing.T) {
	setQ := func(q *Quirks, on bool) { q.ShiftSetVxVy = on }
	for _, tc := range []struct {
		name         string
		low          byte
		vf, vy       uint8
		wantOn, want uint8 // wantOn: shifting Vy; want: shifting VF
	}{
		// VF = 81 has both end bits set and V1 = 02 has neither, so the flag depends on the source
		{"8xy6", 0x6, 0x81, 0x02, 0, 1},
		{"8xyE", 0xe, 0x81, 0x02, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eachQuirkConfig(t, setQ, func(t *testing.T, q Quirks, on bool) {
				m := newMachineWithOpts(t, []byte{0x8f, 0x10 | tc.low}, WithQuirks(q)) // shift VF, V1
				m.regV[0xf], m.regV[1] = tc.vf, tc.vy
				step(t, m)
				want := tc.want
				if on {
					want = tc.wantOn
				}
				if m.regV[0xf] != want {
					t.Errorf("VF = %02x, want %02x", m.regV[0xf], want)
				}
			})
		})
	}
}

// ---------------------------------------------------------------------------
// JumpTopNibbleVx: Bnnn
// ---------------------------------------------------------------------------

// With the quirk off, Bnnn jumps to nnn + V0. With it on, Bxnn jumps to xnn + Vx:
// the whole 12-bit address, with the register named by its top nibble.
func TestQuirkJump(t *testing.T) {
	setQ := func(q *Quirks, on bool) { q.JumpTopNibbleVx = on }
	// Every register as the top nibble
	for x := range byte(16) {
		// Low bytes: zero, a small value and one with the top bit set
		for _, nn := range []byte{0x00, 0x34, 0xa0} {
			addr := uint16(x)<<8 | uint16(nn)
			t.Run(fmt.Sprintf("B%03X", addr), func(t *testing.T) {
				eachQuirkConfig(t, setQ, func(t *testing.T, q Quirks, on bool) {
					m := newMachineWithOpts(t, []byte{0xb0 | x, nn}, WithQuirks(q))
					for i := range m.regV {
						m.regV[i] = uint8(0x10 * (i + 1) % 0xff) // all different
					}
					// A small V0, different from every other register
					m.regV[0] = 0x07
					v0, vx := m.regV[0], m.regV[x]
					step(t, m)
					want := addr + uint16(v0)
					if on {
						want = addr + uint16(vx)
					}
					if m.pc != want {
						t.Errorf("pc = %03x, want %03x (V0 = %02x, V%X = %02x)", m.pc, want, v0, x, vx)
					}
				})
			})
		}
	}
}

// The register that is not used must not matter.
func TestQuirkJumpIgnoresTheOtherRegister(t *testing.T) {
	for _, on := range []bool{true, false} {
		t.Run(fmt.Sprint(on), func(t *testing.T) {
			q := quirksWith(false, func(q *Quirks) { q.JumpTopNibbleVx = on })
			var pcs []uint16
			// The unused register at its minimum, a middle value and its maximum
			for _, other := range []uint8{0x00, 0x55, 0xff} {
				m := newMachineWithOpts(t, []byte{0xb3, 0x20}, WithQuirks(q)) // B320
				// V0 and V3 start different, so it matters which one is used
				m.regV[0], m.regV[3] = 0x11, 0x22
				if on {
					m.regV[0] = other // quirk on: V0 is irrelevant
				} else {
					m.regV[3] = other // quirk off: V3 is irrelevant
				}
				step(t, m)
				pcs = append(pcs, m.pc)
			}
			if pcs[0] != pcs[1] || pcs[1] != pcs[2] {
				t.Errorf("pc varied with the unused register: %03x", pcs)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// ClipSprites: Dxyn
// ---------------------------------------------------------------------------

// drawAt returns a machine with the given quirks, after running a program that
// draws sprite with its top left corner at (x, y).
func drawAt(t *testing.T, q Quirks, x, y uint8, sprite []byte) *Machine {
	t.Helper()
	m := newMachineWithOpts(t, []byte{
		0xa3, 0x00, // LD I, 0x300
		0xd0, 0x10 | uint8(len(sprite)), // DRW V0, V1, len
	}, WithQuirks(q))
	copy(m.mem[0x300:], sprite)
	m.regV[0], m.regV[1] = x, y
	step(t, m) // LD I
	stepDraw(t, m)
	return m
}

// stepDraw runs the draw at the program counter to its end. A draw that has to wait
// for a tick gets one, since a tick from before the draw started doesn't count.
func stepDraw(t *testing.T, m *Machine) {
	t.Helper()
	at := m.pc
	step(t, m)
	if m.pc != at {
		return
	}
	m.Tick()
	step(t, m)
	if m.pc == at {
		t.Fatalf("the draw at %03x is still waiting after a tick", at)
	}
}

// With the quirk on, pixels that run off the right or bottom edge are dropped.
// With it off, they wrap to the opposite edge. A full-width row at (60, 30) shows
// both: columns 64-67 of rows 30 and 31 go to columns 0-3 of the same rows, and the
// third row (32) goes to the top of the screen.
func TestQuirkClipSprites(t *testing.T) {
	setQ := func(q *Quirks, on bool) { q.ClipSprites = on }
	eachQuirkConfig(t, setQ, func(t *testing.T, q Quirks, on bool) {
		m := drawAt(t, q, 60, 30, []byte{0xff, 0xff, 0xff})
		f := m.Framebuffer()
		// The part that is on the screen is the same either way: rows 30 and 31, columns 60-63
		for _, y := range []int{30, 31} {
			if got, want := f.rowString(y)[60:], "####"; got != want {
				t.Errorf("row %d columns 60-63 = %q, want %q", y, got, want)
			}
		}
		wantLit := 8
		if !on {
			wantLit = 24
		}
		if n := litPixels(f); n != wantLit {
			t.Errorf("%d pixels lit, want %d\n%s", n, wantLit, f)
		}
		// Rows 30, 31 and 0 at columns 0-3: lit only if wrapped
		for _, y := range []int{30, 31, 0} {
			if got, want := f.rowString(y)[:5], map[bool]string{true: ".....", false: "####."}[on]; got != want {
				t.Errorf("row %d columns 0-4 = %q, want %q", y, got, want)
			}
		}
		// The third row wraps to the top, and only there
		if got, want := f.rowString(0)[60:], map[bool]string{true: "....", false: "####"}[on]; got != want {
			t.Errorf("row 0 columns 60-63 = %q, want %q", got, want)
		}
	})
}

// The start position wraps whether or not the quirk is on, and a sprite that fits
// after wrapping the start is not affected by the quirk.
func TestQuirkClipSpritesStartPositionWrapsEitherWay(t *testing.T) {
	setQ := func(q *Quirks, on bool) { q.ClipSprites = on }
	eachQuirkConfig(t, setQ, func(t *testing.T, q Quirks, on bool) {
		// (66, 34) is (2, 2) on a 64x32 screen
		m := drawAt(t, q, 66, 34, []byte{0xf0, 0xf0})
		for _, y := range []int{2, 3} {
			if got, want := m.Framebuffer().rowString(y)[:8], "..####.."; got != want {
				t.Errorf("row %d = %q, want %q", y, got, want)
			}
		}
		if n := litPixels(m.Framebuffer()); n != 8 {
			t.Errorf("%d pixels lit, want 8", n)
		}
	})
}

// A wrapped pixel can collide with a lit pixel at the opposite edge, and VF shows
// it. With clipping the dropped pixels cannot collide with anything.
func TestQuirkClipSpritesCollisions(t *testing.T) {
	setQ := func(q *Quirks, on bool) { q.ClipSprites = on }
	tests := []struct {
		name string
		x, y uint8
		lit  [2]int // a pixel lit before the draw, which only wrapping reaches
	}{
		{"right edge to left", 60, 0, [2]int{0, 0}},
		{"bottom edge to top", 0, 31, [2]int{0, 0}},
		{"corner", 60, 31, [2]int{0, 0}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			eachQuirkConfig(t, setQ, func(t *testing.T, q Quirks, on bool) {
				m := newMachineWithOpts(t, []byte{
					0xa3, 0x00, // LD I, 0x300
					0xd0, 0x12, // DRW V0, V1, 2
				}, WithQuirks(q))
				m.mem[0x300], m.mem[0x301] = 0xff, 0xff
				m.regV[0], m.regV[1], m.regV[0xf] = tt.x, tt.y, 0xaa
				m.Framebuffer().DrawSprite(tt.lit[0], tt.lit[1], []byte{0x80})
				step(t, m) // LD I
				stepDraw(t, m)
				// VF = 1 only if the pixel at (0, 0) was reached by wrapping
				want := uint8(1)
				if on {
					want = 0
				}
				if m.regV[0xf] != want {
					t.Errorf("VF = %d, want %d", m.regV[0xf], want)
				}
			})
		})
	}
}

// ---------------------------------------------------------------------------
// DisplayWait: Dxyn
// ---------------------------------------------------------------------------

// displayWaitROM draws the font glyph "0" twice (the second draw erases it), then
// halts.
var displayWaitROM = []byte{
	0xa0, 0x50, // 200: LD I, font "0"
	0xd0, 0x15, // 202: DRW V0, V1, 5
	0xd0, 0x15, // 204: DRW V0, V1, 5
	0x12, 0x06, // 206: JP 206
}

const (
	firstDrawPC  = 0x202 // address of the first DRW
	secondDrawPC = 0x204 // address of the second DRW
)

// With the quirk on, a draw does nothing until a tick: the program counter stays
// on it, however often it runs, and nothing else changes. With the quirk off it
// draws at once.
func TestQuirkDisplayWait(t *testing.T) {
	setQ := func(q *Quirks, on bool) { q.DisplayWait = on }
	eachQuirkConfig(t, setQ, func(t *testing.T, q Quirks, on bool) {
		m := newMachineWithOpts(t, displayWaitROM, WithQuirks(q))
		m.regV[0xf], m.regV[0], m.regV[1] = 0xaa, 3, 4
		step(t, m) // LD I
		if !on {
			step(t, m)
			if m.pc != secondDrawPC || litPixels(m.Framebuffer()) == 0 || m.regV[0xf] != 0 {
				t.Errorf("pc = %03x, lit = %d, VF = %02x, want 204, a glyph and 0 (drawn at once)",
					m.pc, litPixels(m.Framebuffer()), m.regV[0xf])
			}
			return
		}
		for i := range 5 {
			step(t, m)
			if m.pc != firstDrawPC {
				t.Fatalf("attempt %d: pc = %03x, want %03x (still waiting)", i+1, m.pc, firstDrawPC)
			}
			if n := litPixels(m.Framebuffer()); n != 0 {
				t.Fatalf("attempt %d: %d pixels lit while waiting, want 0", i+1, n)
			}
			if m.regV[0xf] != 0xaa {
				t.Fatalf("attempt %d: VF = %02x while waiting, want aa (untouched)", i+1, m.regV[0xf])
			}
			if m.regI != BuiltinFontAddress || m.regV[0] != 3 || m.regV[1] != 4 {
				t.Fatalf("attempt %d: registers changed while waiting", i+1)
			}
		}
	})
}

// A tick lets the draw that was waiting through, and only that one: the next draw
// starts a wait of its own, and needs a tick of its own, however many ticks came
// before it.
func TestQuirkDisplayWaitOneDrawPerTick(t *testing.T) {
	setQ := func(q *Quirks, on bool) { q.DisplayWait = on }
	eachQuirkConfig(t, setQ, func(t *testing.T, q Quirks, on bool) {
		m := newMachineWithOpts(t, displayWaitROM, WithQuirks(q))
		step(t, m) // LD I
		step(t, m) // first DRW
		if on {
			if m.pc != firstDrawPC || litPixels(m.Framebuffer()) != 0 {
				t.Fatalf("first draw: pc = %03x, lit = %d, want it to wait at %03x", m.pc, litPixels(m.Framebuffer()), firstDrawPC)
			}
			// Two ticks while it waits
			m.Tick()
			m.Tick()
			step(t, m)
		}
		if m.pc != secondDrawPC || litPixels(m.Framebuffer()) == 0 {
			t.Fatalf("first draw: pc = %03x, lit = %d, want 204 and a glyph", m.pc, litPixels(m.Framebuffer()))
		}
		step(t, m) // second DRW
		if !on {
			// No wait: the second draw erases the glyph at once
			if m.pc != 0x206 || litPixels(m.Framebuffer()) != 0 {
				t.Errorf("second draw: pc = %03x, lit = %d, want 206 and a blank screen", m.pc, litPixels(m.Framebuffer()))
			}
			return
		}
		// The second tick was not saved up for this draw
		if m.pc != secondDrawPC || litPixels(m.Framebuffer()) == 0 {
			t.Fatalf("second draw: pc = %03x, lit = %d, want it to wait at 204 with the glyph still showing",
				m.pc, litPixels(m.Framebuffer()))
		}
		m.Tick()
		step(t, m)
		if m.pc != 0x206 || litPixels(m.Framebuffer()) != 0 {
			t.Errorf("after a tick: pc = %03x, lit = %d, want 206 and a blank screen", m.pc, litPixels(m.Framebuffer()))
		}
	})
}

// A tick from before the draw started doesn't let it through: the draw waits for
// the next one, as the VIP waits for the next frame.
func TestQuirkDisplayWaitIgnoresEarlierTicks(t *testing.T) {
	q := QuirksCHIP8
	q.DisplayWait = true
	m := newMachineWithOpts(t, displayWaitROM, WithQuirks(q))
	m.Tick()
	m.Tick()
	step(t, m) // LD I
	step(t, m) // DRW
	if m.pc != firstDrawPC || litPixels(m.Framebuffer()) != 0 {
		t.Fatalf("pc = %03x, lit = %d, want the draw to wait at %03x despite the earlier ticks", m.pc, litPixels(m.Framebuffer()), firstDrawPC)
	}
	m.Tick()
	step(t, m)
	if m.pc != secondDrawPC || litPixels(m.Framebuffer()) == 0 {
		t.Errorf("after a tick: pc = %03x, lit = %d, want 204 and a glyph", m.pc, litPixels(m.Framebuffer()))
	}
}

// A draw that had to wait sets VF as any draw does.
func TestQuirkDisplayWaitStillSetsVF(t *testing.T) {
	q := QuirksCHIP8
	q.DisplayWait = true
	m := newMachineWithOpts(t, displayWaitROM, WithQuirks(q))
	step(t, m) // LD I
	stepDraw(t, m)
	if m.regV[0xf] != 0 {
		t.Errorf("VF = %d after drawing on a blank screen, want 0", m.regV[0xf])
	}
	stepDraw(t, m) // erases the glyph: every pixel collides
	if m.regV[0xf] != 1 {
		t.Errorf("VF = %d after erasing the glyph, want 1", m.regV[0xf])
	}
}

// Only Dxyn waits. Every other instruction runs without a tick, including 00E0.
func TestQuirkDisplayWaitOnlyAffectsDraws(t *testing.T) {
	q := QuirksCHIP8
	q.DisplayWait = true
	m := newMachineWithOpts(t, []byte{
		0x00, 0xe0, // CLS
		0x60, 0x07, // LD V0, 7
		0xa3, 0x00, // LD I, 0x300
		0x70, 0x01, // ADD V0, 1
		0x80, 0x04, // ADD V0, V0
	}, WithQuirks(q))
	for i := range 5 {
		step(t, m)
		if want := uint16(0x202 + 2*i); m.pc != want {
			t.Fatalf("instruction %d: pc = %03x, want %03x", i+1, m.pc, want)
		}
	}
	if m.regV[0] != 16 {
		t.Errorf("V0 = %d, want 16", m.regV[0])
	}
}

// Loading a program resets the machine, and a draw that was waiting goes with the
// rest of the state: the next program's first draw waits for one tick of its own, not
// for however many the old one had counted.
func TestQuirkDisplayWaitLoadForgetsTicks(t *testing.T) {
	q := QuirksCHIP8
	q.DisplayWait = true
	m := newMachineWithOpts(t, displayWaitROM, WithQuirks(q))
	for range 5 {
		m.Tick()
	}
	step(t, m) // LD I
	step(t, m) // DRW: starts to wait
	if m.pc != firstDrawPC {
		t.Fatalf("pc = %03x, want the draw to wait at %03x", m.pc, firstDrawPC)
	}
	if err := m.Load(bytes.NewReader(displayWaitROM)); err != nil {
		t.Fatal(err)
	}
	step(t, m) // LD I
	step(t, m) // DRW: waits for a new tick
	if m.pc != firstDrawPC || litPixels(m.Framebuffer()) != 0 {
		t.Fatalf("pc = %03x, lit = %d, want the draw to wait at %03x", m.pc, litPixels(m.Framebuffer()), firstDrawPC)
	}
	m.Tick()
	step(t, m)
	if m.pc != secondDrawPC || litPixels(m.Framebuffer()) == 0 {
		t.Errorf("after one tick: pc = %03x, lit = %d, want 204 and a glyph", m.pc, litPixels(m.Framebuffer()))
	}
}

// The tick that the auto-ticker produces counts as well as a call to Tick.
func TestQuirkDisplayWaitAutoTick(t *testing.T) {
	q := QuirksCHIP8
	q.DisplayWait = true
	m := newMachineWithOpts(t, displayWaitROM, WithQuirks(q), WithAutoTick(true))
	step(t, m) // LD I
	// The ticker fires every TickDuration (about 16ms); the margin is for a loaded machine
	deadline := time.Now().Add(10 * time.Second)
	for m.pc == firstDrawPC {
		if time.Now().After(deadline) {
			t.Fatalf("the draw never went through, pc = %03x", m.pc)
		}
		step(t, m)
		time.Sleep(time.Millisecond)
	}
	if m.pc != secondDrawPC || litPixels(m.Framebuffer()) == 0 {
		t.Errorf("pc = %03x, lit = %d, want 204 and a glyph", m.pc, litPixels(m.Framebuffer()))
	}
}

// Errors in a draw are still reported once it runs. (Whether a draw that would
// fail waits for a tick first is not pinned here.)
func TestQuirkDisplayWaitStillReportsErrors(t *testing.T) {
	q := QuirksCHIP8
	q.DisplayWait = true
	m := newMachineWithOpts(t, []byte{
		0xaf, 0xff, // LD I, 0xfff
		0xd0, 0x15, // DRW V0, V1, 5: reads past the end of memory
	}, WithQuirks(q))
	step(t, m) // LD I
	step(t, m) // DRW: waits
	m.Tick()
	wantErrContaining(t, m.Step(), "past end of memory")
}

// A draw that fails leaves nothing behind: the draw after it still waits for a tick of
// its own. (A caller can log the error and carry on, since the program counter has
// already moved past the bad draw.)
func TestQuirkDisplayWaitErrorLeavesNoWaitBehind(t *testing.T) {
	q := QuirksCHIP8
	q.DisplayWait = true
	m := newMachineWithOpts(t, []byte{
		0xaf, 0xff, // 200: LD I, 0xfff
		0xd0, 0x15, // 202: DRW V0, V1, 5: reads past the end of memory
		0xa0, 0x50, // 204: LD I, font "0"
		0xd0, 0x15, // 206: DRW V0, V1, 5
		0x12, 0x08, // 208: JP 208
	}, WithQuirks(q))
	step(t, m) // LD I
	step(t, m) // bad DRW: waits
	m.Tick()
	wantErrContaining(t, m.Step(), "past end of memory")
	if m.pc != 0x204 {
		t.Fatalf("pc = %03x after the error, want 204", m.pc)
	}
	step(t, m) // LD I
	step(t, m) // the next DRW
	if m.pc != 0x206 || litPixels(m.Framebuffer()) != 0 {
		t.Fatalf("pc = %03x, lit = %d, want the draw to wait at 206 for a tick of its own", m.pc, litPixels(m.Framebuffer()))
	}
	m.Tick()
	step(t, m)
	if m.pc != 0x208 || litPixels(m.Framebuffer()) == 0 {
		t.Errorf("after a tick: pc = %03x, lit = %d, want 208 and a glyph", m.pc, litPixels(m.Framebuffer()))
	}
}

// Ticking from another goroutine while another one runs the machine: the program
// draws in a loop, so every tick lets exactly one draw through, and not one more.
// Each tick is delivered only after the draw for the one before has been seen, so
// the count of draws must equal the count of ticks at every point, not just stay
// below it.
func TestQuirkDisplayWaitConcurrentTicks(t *testing.T) {
	const ticks = 20
	q := QuirksCHIP8
	q.DisplayWait = true
	m := newMachineWithOpts(t, []byte{
		0xa0, 0x50, // 200: LD I, font "0"
		0xd0, 0x15, // 202: DRW V0, V1, 5
		0x72, 0x01, // 204: ADD V2, 1 (counts the draws)
		0x12, 0x02, // 206: JP 202
	}, WithQuirks(q))
	draws := func() int {
		m.mu.Lock()
		defer m.mu.Unlock()
		return int(m.regV[2])
	}

	var stop atomic.Bool
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for !stop.Load() {
			if err := m.Step(); err != nil {
				t.Errorf("Step: %s", err)
				return
			}
			// Let the test goroutine run, even with a single processor
			runtime.Gosched()
		}
	}()
	defer func() {
		stop.Store(true)
		wg.Wait()
	}()

	// Waits until the draws reach want, giving up if the machine is starved
	waitFor := func(want int) bool {
		deadline := time.Now().Add(5 * time.Second)
		for draws() < want {
			if time.Now().After(deadline) {
				return false
			}
			time.Sleep(100 * time.Microsecond)
		}
		return true
	}
	// Waits until the draw has started to wait. A tick from before that doesn't count,
	// so the test must not deliver one while the machine is between two draws.
	waitUntilWaiting := func() bool {
		deadline := time.Now().Add(5 * time.Second)
		for {
			m.mu.Lock()
			waiting := m.drawReadyTick != 0
			m.mu.Unlock()
			if waiting {
				return true
			}
			if time.Now().After(deadline) {
				return false
			}
			time.Sleep(100 * time.Microsecond)
		}
	}
	// Gives a draw that shouldn't happen a chance to happen
	settle := func() { time.Sleep(time.Millisecond) }

	if !waitUntilWaiting() {
		t.Fatalf("the first draw never started to wait")
	}
	settle()
	if n := draws(); n != 0 {
		t.Fatalf("%d draws before the first tick, want 0", n)
	}
	for i := 1; i <= ticks; i++ {
		if !waitUntilWaiting() {
			t.Fatalf("draw %d never started to wait", i)
		}
		m.Tick()
		if !waitFor(i) {
			t.Fatalf("tick %d: the draw never went through, draws = %d", i, draws())
		}
		settle()
		if n := draws(); n != i {
			t.Fatalf("after tick %d: %d draws, want %d (one per tick)", i, n, i)
		}
	}
	// The worker must reach its next draw and wait there, without a further draw
	if !waitUntilWaiting() {
		t.Fatalf("the draw after the last tick never started to wait")
	}
	settle()
	// Read together, so the check can't see a draw that has moved on from the wait
	m.mu.Lock()
	pc, waiting, n := m.pc, m.drawReadyTick != 0, int(m.regV[2])
	m.mu.Unlock()
	if pc != 0x202 || !waiting || n != ticks {
		t.Fatalf("at the end: pc = %03x, waiting = %v, %d draws, want 202, true, %d", pc, waiting, n, ticks)
	}
}

// A machine built with no options waits for a tick before it draws, because the
// default quirks are the CHIP-8 preset. The helpers that build machines for the other
// tests turn the wait off (testQuirks), so this is what shows that the tests that use
// them run without the real default only on purpose.
func TestDefaultMachineWaitsForDisplay(t *testing.T) {
	m := NewMachine()
	if err := m.Load(bytes.NewReader(displayWaitROM)); err != nil {
		t.Fatal(err)
	}
	step(t, m) // LD I
	step(t, m) // DRW, with no tick
	if m.pc != firstDrawPC || litPixels(m.Framebuffer()) != 0 {
		t.Errorf("pc = %03x, lit = %d, want the draw to wait at %03x", m.pc, litPixels(m.Framebuffer()), firstDrawPC)
	}
	m.Tick()
	step(t, m)
	if m.pc != secondDrawPC || litPixels(m.Framebuffer()) == 0 {
		t.Errorf("after a tick: pc = %03x, lit = %d, want 204 and a glyph", m.pc, litPixels(m.Framebuffer()))
	}
}

// The machines that the test helpers build don't wait, and are otherwise the CHIP-8
// preset.
func TestHelperMachinesDoNotWait(t *testing.T) {
	if testQuirks.DisplayWait {
		t.Fatalf("testQuirks has the display wait on")
	}
	want := QuirksCHIP8
	want.DisplayWait = false
	if testQuirks != want {
		t.Errorf("testQuirks = %+v, want the CHIP-8 preset without the wait: %+v", testQuirks, want)
	}
	seeded := seededMachine(1)
	if err := seeded.Load(bytes.NewReader(displayWaitROM)); err != nil {
		t.Fatal(err)
	}
	machines := map[string]*Machine{
		"newMachineWithROM":  newMachineWithROM(t, displayWaitROM),
		"newMachineWithOpts": newMachineWithOpts(t, displayWaitROM),
		"seededMachine":      seeded,
	}
	for name, m := range machines {
		t.Run(name, func(t *testing.T) {
			if m.quirks != testQuirks {
				t.Errorf("quirks = %+v, want testQuirks", m.quirks)
			}
			step(t, m) // LD I
			step(t, m) // DRW, with no tick
			if m.pc != secondDrawPC || litPixels(m.Framebuffer()) == 0 {
				t.Errorf("pc = %03x, lit = %d, want 204 and a glyph (no wait)", m.pc, litPixels(m.Framebuffer()))
			}
		})
	}
}

// A WithQuirks among the options of newMachineWithOpts replaces testQuirks, and does
// so whichever way it is written. If the helper put its default after the options,
// the tests that choose their quirks would silently get testQuirks instead.
func TestHelperOptionsOverrideTestQuirks(t *testing.T) {
	for _, q := range []Quirks{QuirksCHIP8, {}, quirksWith(true, nil)} {
		if m := newMachineWithOpts(t, displayWaitROM, WithQuirks(q)); m.quirks != q {
			t.Errorf("quirks = %+v, want the %+v that was asked for", m.quirks, q)
		}
	}
	// Among other options, and with a later WithQuirks winning over an earlier one
	a, b := quirksWith(true, nil), quirksWith(false, nil)
	m := newMachineWithOpts(t, displayWaitROM, WithQuirks(a), WithAutoTick(false), WithQuirks(b))
	if m.quirks != b {
		t.Errorf("quirks = %+v, want the last one, %+v", m.quirks, b)
	}
}

// ---------------------------------------------------------------------------
// The default quirks, with the existing behaviour they must not break
// ---------------------------------------------------------------------------

// A machine built with no options behaves as the original VIP for each quirk.
func TestDefaultMachineBehavesLikeTheVIP(t *testing.T) {
	m := newMachineWithROM(t, []byte{
		0x81, 0x21, // OR V1, V2
		0x83, 0x46, // SHR V3, V4 (V3 = V4 >> 1)
		0xb2, 0x00, // JP V0, 0x200
	})
	// VF = aa shows a reset; V3 = ff shows a shift of V4 (08) in place of V3
	m.regV[1], m.regV[2], m.regV[3], m.regV[4], m.regV[0xf] = 1, 2, 0xff, 8, 0xaa
	step(t, m)
	if m.regV[0xf] != 0 {
		t.Errorf("VF = %02x after OR, want 0 (VF reset)", m.regV[0xf])
	}
	step(t, m)
	if m.regV[3] != 4 {
		t.Errorf("V3 = %02x after SHR V3, V4, want 04 (shifts Vy)", m.regV[3])
	}
	// V0 = 10 is the offset; V2 = 99 would give another address if it were used
	m.regV[0], m.regV[2] = 0x10, 0x99
	step(t, m)
	// 0x200 + V0 (0x10)
	if m.pc != 0x210 {
		t.Errorf("pc = %03x after JP V0, 200, want 210 (adds V0)", m.pc)
	}
}

// A machine built with no options clips sprites, as the original VIP does.
func TestDefaultMachineClipsSprites(t *testing.T) {
	m := drawAt(t, QuirksCHIP8, 60, 30, []byte{0xff, 0xff, 0xff})
	if n := litPixels(m.Framebuffer()); n != 8 {
		t.Errorf("%d pixels lit, want 8 (clipped)\n%s", n, m.Framebuffer())
	}
}

// ---------------------------------------------------------------------------
// The zero value
// ---------------------------------------------------------------------------

// A Quirks that isn't built from a preset has every quirk off, and that is not the
// same as the CHIP-8 preset. This pins what "off" means for each quirk, so that a
// change to it is deliberate: someone who writes WithQuirks(Quirks{IncrementI:
// false}) to get "CHIP-8 without the I increment" instead gets all six quirks off.
func TestZeroQuirksTurnEverythingOff(t *testing.T) {
	m := newMachineWithOpts(t, []byte{
		0x81, 0x21, // OR V1, V2
		0x83, 0x46, // SHR V3, V4
		0xa3, 0x00, // LD I, 0x300
		0xf1, 0x55, // LD [I], V0-V1
		0xb2, 0x00, // JP V0, 0x200
	}, WithQuirks(Quirks{}))
	// VF = aa shows a reset; V3 = 81, V4 = 08 tell a shift of V3 (40) from one of V4 (04)
	m.regV[0], m.regV[1], m.regV[2], m.regV[3], m.regV[4], m.regV[0xf] = 0x10, 1, 2, 0x81, 0x08, 0xaa
	step(t, m)
	if m.regV[0xf] != 0xaa {
		t.Errorf("VF = %02x after OR, want aa (no VF reset)", m.regV[0xf])
	}
	step(t, m)
	if m.regV[3] != 0x40 {
		t.Errorf("V3 = %02x after SHR V3, V4, want 40 (V3 shifted in place, V4 ignored)", m.regV[3])
	}
	// LD I, then Fx55
	step(t, m)
	step(t, m)
	if m.regI != 0x300 {
		t.Errorf("I = %03x after Fx55, want 300 (no increment)", m.regI)
	}
	if m.mem[0x300] != 0x10 || m.mem[0x301] != 0x03 {
		t.Errorf("mem[300..301] = %02x %02x after Fx55, want 10 03 (V0, and V1 after the OR)", m.mem[0x300], m.mem[0x301])
	}
	// V0 = 10 is the offset; V2 = 99 would give another address if it were used
	m.regV[0], m.regV[2] = 0x10, 0x99
	step(t, m)
	// 0x200 + V0 (0x10)
	if m.pc != 0x210 {
		t.Errorf("pc = %03x after JP V0, 200, want 210 (adds V0)", m.pc)
	}
}

// ClipSprites is off in a zero Quirks, so sprites wrap. (CHIP-8 clips, so this is
// another way that Quirks{} is not the CHIP-8 preset.)
func TestZeroQuirksWrapSprites(t *testing.T) {
	m := drawAt(t, Quirks{}, 60, 30, []byte{0xff, 0xff, 0xff})
	if n := litPixels(m.Framebuffer()); n != 24 {
		t.Errorf("%d pixels lit, want 24 (wrapped)\n%s", n, m.Framebuffer())
	}
}

// DisplayWait is off in a zero Quirks, so a draw doesn't wait for a tick. (CHIP-8
// waits, so this is one more way that Quirks{} is not the CHIP-8 preset.)
func TestZeroQuirksDoNotWaitForDisplay(t *testing.T) {
	m := newMachineWithOpts(t, displayWaitROM, WithQuirks(Quirks{}))
	step(t, m) // LD I
	step(t, m) // DRW, with no tick
	if m.pc != secondDrawPC || litPixels(m.Framebuffer()) == 0 {
		t.Errorf("pc = %03x, lit = %d, want 204 and a glyph (no wait)", m.pc, litPixels(m.Framebuffer()))
	}
}
