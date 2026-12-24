package engine

import "sync/atomic"

// ChainStats is what the service counted for one chain since it started,
// and where the chain stands now.
type ChainStats struct {
	Name string
	ID   uint64
	// Passes are the rounds of the chain's loop, PassesFailed those among
	// them that ended in an error.
	Passes, PassesFailed int64
	// Batches are the batches committed, Logs the logs the handlers
	// handled in them, Files the files written.
	Batches, Logs, Files int64
	// Blocks are the blocks the chain advanced by, with and without logs.
	Blocks int64
	// Oversized counts the files written although they were above the
	// size no file of their kind should have.
	Oversized int64
	// Block is the last block indexed and Finalized the finalized block
	// the chain was told last; zero if it was not told one yet.
	Block, Finalized uint64
}

// Since returns the statistics with the counts of the time since earlier
// was taken; where the chain stands stays as it is.
func (s ChainStats) Since(earlier ChainStats) ChainStats {
	s.Passes -= earlier.Passes
	s.PassesFailed -= earlier.PassesFailed
	s.Batches -= earlier.Batches
	s.Logs -= earlier.Logs
	s.Files -= earlier.Files
	s.Blocks -= earlier.Blocks
	s.Oversized -= earlier.Oversized

	return s
}

// Behind returns how many blocks the chain is behind the finalized block it
// was told last.
func (s ChainStats) Behind() uint64 {
	if s.Finalized <= s.Block {
		return 0
	}

	return s.Finalized - s.Block
}

// StatsReader is implemented by the Service NewService returns.
type StatsReader interface {
	// ChainStats returns the statistics of every chain, in the order the
	// chains were given. It is empty before Start.
	ChainStats() []ChainStats
}

// chainCounters are the numbers of one chain's loop behind ChainStats.
type chainCounters struct {
	passes, passesFailed atomic.Int64
	batches, logs, files atomic.Int64
	blocks               atomic.Int64
	oversized            atomic.Int64
	block, finalized     atomic.Uint64
}

func (r *runner) stats() ChainStats {
	return ChainStats{
		Name: r.chain.Info.Name, ID: r.chain.Info.ID,
		Passes: r.counted.passes.Load(), PassesFailed: r.counted.passesFailed.Load(),
		Batches: r.counted.batches.Load(), Logs: r.counted.logs.Load(), Files: r.counted.files.Load(),
		Blocks: r.counted.blocks.Load(), Oversized: r.counted.oversized.Load(),
		Block: r.counted.block.Load(), Finalized: r.counted.finalized.Load(),
	}
}

// ChainStats returns the statistics of every chain.
func (s *service) ChainStats() []ChainStats {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := make([]ChainStats, 0, len(s.runners))
	for _, run := range s.runners {
		out = append(out, run.stats())
	}

	return out
}
