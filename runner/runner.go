package runner

import (
	"context"
	"image"
	"io"
	"sync"
	"time"

	"github.com/agaffney/gremul8/machine"
)

const (
	DefaultStepsPerFrame = 20
)

type (
	SoundFunc   func(bool)
	DisplayFunc func(image.Image)
)

type Runner struct {
	mu            sync.Mutex
	muKeyPressed  sync.Mutex
	machineOpts   []machine.Option
	machine       *machine.Machine
	stepsPerFrame int
	soundFunc     SoundFunc
	displayFunc   DisplayFunc
	keyPressed    [machine.KeyCount]bool
	keyHeld       [machine.KeyCount]bool
}

func NewRunner(opts ...Option) *Runner {
	r := &Runner{
		stepsPerFrame: DefaultStepsPerFrame,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(r)
		}
	}
	r.machineOpts = append(r.machineOpts, machine.WithAutoTick(false))
	r.machine = machine.New(r.machineOpts...)
	return r
}

func (r *Runner) Frame() error {
	r.mu.Lock()
	r.machine.Tick()
	// Apply current key state, both for keys pressed since the last frame and keys that
	// have remained held down since the previous frame
	r.muKeyPressed.Lock()
	var keyStates [machine.KeyCount]bool
	for k := range machine.KeyCount {
		keyStates[k] = r.keyPressed[k] || r.keyHeld[k]
	}
	r.machine.SetKeys(keyStates)
	r.keyPressed = [machine.KeyCount]bool{}
	r.muKeyPressed.Unlock()
	for range r.stepsPerFrame {
		if err := r.machine.Step(); err != nil {
			r.mu.Unlock()
			return err
		}
	}
	soundActive := r.machine.SoundActive()
	displayImage := r.machine.Framebuffer().Image()
	r.mu.Unlock()
	if r.soundFunc != nil {
		r.soundFunc(soundActive)
	}
	if r.displayFunc != nil {
		r.displayFunc(displayImage)
	}
	return nil
}

func (r *Runner) Run(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	ticker := time.NewTicker(machine.TickDuration)
	defer func() {
		if r.soundFunc != nil {
			r.soundFunc(false)
		}
		ticker.Stop()
	}()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
		if err := r.Frame(); err != nil {
			return err
		}
	}
}

func (r *Runner) Load(reader io.Reader) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.machine.Load(reader); err != nil {
		return err
	}
	r.muKeyPressed.Lock()
	r.keyHeld = [machine.KeyCount]bool{}
	r.keyPressed = [machine.KeyCount]bool{}
	r.muKeyPressed.Unlock()
	return nil
}

func (r *Runner) KeyDown(k uint8) {
	if int(k) >= machine.KeyCount {
		return
	}
	r.muKeyPressed.Lock()
	defer r.muKeyPressed.Unlock()
	// Only show a key as just pressed if it wasn't already being held
	if !r.keyHeld[k] {
		r.keyPressed[k] = true
	}
	// Key is held down
	r.keyHeld[k] = true
}

func (r *Runner) KeyUp(k uint8) {
	if int(k) >= machine.KeyCount {
		return
	}
	r.muKeyPressed.Lock()
	defer r.muKeyPressed.Unlock()
	// Key is no longer held down
	r.keyHeld[k] = false
}
