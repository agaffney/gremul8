package machine

type Quirks struct {
	ResetVFBitwise  bool
	IncrementI      bool
	JumpTopNibbleVx bool
	ShiftSetVxVy    bool
	ClipSprites     bool
	DisplayWait     bool
}

var (
	QuirksCHIP8 = Quirks{
		ResetVFBitwise:  true,
		IncrementI:      true,
		JumpTopNibbleVx: false,
		ShiftSetVxVy:    true,
		ClipSprites:     true,
		DisplayWait:     true,
	}
)
