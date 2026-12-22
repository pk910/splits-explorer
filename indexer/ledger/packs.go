package ledger

import (
	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

// DetailPacks collects the details of the events of one batch of a chain
// into packs: one file for all of them instead of one per event, of which a
// reader fetches the bytes of a single detail. A pack that is full is
// followed by the next one of the batch.
//
// The packs are a function of the order in which details are added, so a
// batch must add them in an order that is its own. It is used by one
// goroutine.
type DetailPacks struct {
	chain uint64
	batch uint64
	packs [][]byte
}

// NewDetailPacks starts the packs of a batch.
func NewDetailPacks(chain, batch uint64) *DetailPacks {
	return &DetailPacks{chain: chain, batch: batch}
}

// Add appends the file of a detail and returns where it is.
func (p *DetailPacks) Add(detail []byte) *splitspb.DetailRef {
	limit := files.LimitOf(files.KindDetailPack).Hard

	if len(p.packs) == 0 || len(p.packs[len(p.packs)-1])+len(detail) > limit {
		p.packs = append(p.packs, files.NewPack())
	}

	n := len(p.packs) - 1
	offset := len(p.packs[n])
	p.packs[n] = append(p.packs[n], detail...)

	return &splitspb.DetailRef{
		Batch:  p.batch,
		Pack:   uint32(n),
		Offset: uint32(offset),
		Length: uint32(len(detail)),
	}
}

// Files returns the packs. They must be written before any file that holds
// a line with a detail in them.
func (p *DetailPacks) Files() []Output {
	out := make([]Output, 0, len(p.packs))

	for n, pack := range p.packs {
		out = append(out, Output{
			Key:    files.DetailPackKey(p.chain, p.batch, uint32(n)),
			Kind:   files.KindDetailPack,
			Body:   pack,
			Sealed: true,
		})
	}

	return out
}
