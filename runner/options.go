package runner

import (
	"github.com/agaffney/gremul8/machine"
)

type Option func(*Runner)

func WithMachineOpts(opts ...machine.Option) Option {
	return func(r *Runner) {
		r.machineOpts = append(r.machineOpts, opts...)
	}
}

func WithStepsPerFrame(spf int) Option {
	return func(r *Runner) {
		r.stepsPerFrame = max(1, spf)
	}
}

func WithSoundFunc(soundFunc SoundFunc) Option {
	return func(r *Runner) {
		r.soundFunc = soundFunc
	}
}

func WithDisplayFunc(displayFunc DisplayFunc) Option {
	return func(r *Runner) {
		r.displayFunc = displayFunc
	}
}
