package runner

import (
	"context"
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
	DisplayFunc func([][]byte)
)

type Runner struct {
	mu            sync.Mutex
	machineOpts   []machine.Option
	machine       *machine.Machine
	stepsPerFrame int
	soundFunc     SoundFunc
	displayFunc   DisplayFunc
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
	for range r.stepsPerFrame {
		if err := r.machine.Step(); err != nil {
			r.mu.Unlock()
			return err
		}
	}
	soundActive := r.machine.SoundActive()
	displayData := r.machine.Framebuffer().Data()
	r.mu.Unlock()
	if r.soundFunc != nil {
		r.soundFunc(soundActive)
	}
	if r.displayFunc != nil {
		r.displayFunc(displayData)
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
	return r.machine.Load(reader)
}

func (r *Runner) KeyDown(k uint8) {
	r.machine.KeyDown(k)
}

func (r *Runner) KeyUp(k uint8) {
	r.machine.KeyUp(k)
}
