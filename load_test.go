package gremul8

import (
	"bytes"
	"errors"
	"testing"
	"testing/iotest"
)

func TestNewMachineFramebufferDefaults(t *testing.T) {
	m := NewMachine()
	if m.framebuffer == nil {
		t.Fatalf("no framebuffer created")
	}
	if w, h := m.Framebuffer().Size(); w != DefaultFramebufferSizeX || h != DefaultFramebufferSizeY {
		t.Errorf("default framebuffer is %dx%d, want %dx%d", w, h, DefaultFramebufferSizeX, DefaultFramebufferSizeY)
	}
	if n := litPixels(m.Framebuffer()); n != 0 {
		t.Errorf("%d pixels lit on a new machine, want 0", n)
	}
}

func TestMachineDrawReachesFramebuffer(t *testing.T) {
	m := NewMachine(WithQuirks(testQuirks))
	// LD I, font "0"; DRW V0, V0, 5
	if err := m.Load(bytes.NewReader([]byte{0xa0, 0x50, 0xd0, 0x05})); err != nil {
		t.Fatal(err)
	}
	step(t, m)
	step(t, m)
	if litPixels(m.Framebuffer()) == 0 {
		t.Errorf("sprite did not reach the framebuffer")
	}
}

func TestLoadClearsFramebuffer(t *testing.T) {
	m := NewMachine()
	m.Framebuffer().DrawSprite(0, 0, []byte{0xff})
	if err := m.Load(bytes.NewReader([]byte{0x12, 0x00})); err != nil {
		t.Fatal(err)
	}
	if n := litPixels(m.Framebuffer()); n != 0 {
		t.Errorf("%d pixels lit after Load, want 0", n)
	}
}

func TestLoadReadError(t *testing.T) {
	m := NewMachine()
	boom := errors.New("boom")
	if err := m.Load(iotest.ErrReader(boom)); !errors.Is(err, boom) {
		t.Errorf("Load error = %v, want %v", err, boom)
	}
}

func TestLoadReadErrorAfterData(t *testing.T) {
	m := NewMachine()
	boom := errors.New("boom")
	r := &errAfterReader{data: []byte{0x12, 0x00}, err: boom}
	if err := m.Load(r); !errors.Is(err, boom) {
		t.Errorf("Load error = %v, want %v", err, boom)
	}
}

type errAfterReader struct {
	data []byte
	err  error
}

func (r *errAfterReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, r.err
	}
	n := copy(p, r.data)
	r.data = r.data[n:]
	return n, nil
}

func TestLoadEmptyProgram(t *testing.T) {
	m := newMachineWithROM(t, nil)
	if m.pc != RomAddress {
		t.Errorf("pc = %04x, want %04x", m.pc, RomAddress)
	}
	// Memory is zeroed, so the first instruction is 0000, which is unknown
	ok, err := stepNoPanic(t, m)
	if ok {
		wantErrContaining(t, err, "unknown instruction")
	}
	if !fontIntact(m) {
		t.Errorf("font missing after loading an empty program")
	}
}
