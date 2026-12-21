// Package account is one account as the indexer sees it: the folded state of
// an address on one chain, the relations and events it appends, and the rules
// that turn those into object writes (append, seal, compact).
//
// The object layout is described in docs/format.md.
package account

// Limits are the size thresholds of account objects. All of them are
// tunables; DefaultLimits holds the defaults.
type Limits struct {
	// HeadTargetBytes is the size a head should stay under. A head that is
	// larger after a commit is rewritten, sealing its events early.
	HeadTargetBytes int `yaml:"headTargetBytes"`
	// HeadHardCapBytes is the size a head must not exceed. Commit reports
	// heads above it; it cannot shrink them further.
	HeadHardCapBytes int `yaml:"headHardCapBytes"`
	// EventsPerChunk is the number of events in a sealed event chunk.
	EventsPerChunk int `yaml:"eventsPerChunk"`
	// RelationsPerChunk is the number of relations in a sealed relation chunk.
	RelationsPerChunk int `yaml:"relationsPerChunk"`
	// MaxHeadFrames is the number of frames above which a head is rewritten
	// with one frame per stream.
	MaxHeadFrames int `yaml:"maxHeadFrames"`
	// StateCompactBytes is the size of the state frames in a head above
	// which the state stream is folded into one frame.
	StateCompactBytes int `yaml:"stateCompactBytes"`
	// LargeStateBytes is the size of a folded state frame above which the
	// state moves into its own object.
	LargeStateBytes int `yaml:"largeStateBytes"`
	// TombstoneWarn is the number of relation tombstones in a head above
	// which Commit reports the account.
	TombstoneWarn int `yaml:"tombstoneWarn"`
}

// DefaultLimits returns the default thresholds. A head stays small enough to
// be rewritten on every change (target 64 KiB, limit 256 KiB); events are
// sealed in chunks of 1,000 and relations in chunks of 2,000, so that a page
// of a list costs one immutable object; a head with more than 32 frames or
// more than 16 KiB of state frames is folded; a folded state above 48 KiB
// moves into its own object.
func DefaultLimits() Limits {
	return Limits{
		HeadTargetBytes:   64 << 10,
		HeadHardCapBytes:  256 << 10,
		EventsPerChunk:    1000,
		RelationsPerChunk: 2000,
		MaxHeadFrames:     32,
		StateCompactBytes: 16 << 10,
		LargeStateBytes:   48 << 10,
		TombstoneWarn:     500,
	}
}

// WithDefaults fills every threshold that is not positive with its default.
func (l Limits) WithDefaults() Limits {
	def := DefaultLimits()

	fill := func(value *int, fallback int) {
		if *value <= 0 {
			*value = fallback
		}
	}

	fill(&l.HeadTargetBytes, def.HeadTargetBytes)
	fill(&l.HeadHardCapBytes, def.HeadHardCapBytes)
	fill(&l.EventsPerChunk, def.EventsPerChunk)
	fill(&l.RelationsPerChunk, def.RelationsPerChunk)
	fill(&l.MaxHeadFrames, def.MaxHeadFrames)
	fill(&l.StateCompactBytes, def.StateCompactBytes)
	fill(&l.LargeStateBytes, def.LargeStateBytes)
	fill(&l.TombstoneWarn, def.TombstoneWarn)

	return l
}
