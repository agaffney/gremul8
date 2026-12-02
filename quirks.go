package gremul8

type Quirks struct {
	ResetVFBitwise  bool
	IncrementI      bool
	JumpTopNibbleVx bool
	ShiftSetVxVy    bool
	ClipSprites     bool
}

var (
	QuirksCHIP8 = Quirks{
		ResetVFBitwise:  true,
		IncrementI:      true,
		JumpTopNibbleVx: false,
		ShiftSetVxVy:    true,
		ClipSprites:     true,
	}
)
