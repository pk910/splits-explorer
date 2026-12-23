package prices

import (
	"bytes"
	"fmt"
	"sort"

	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

// maxPageBits bounds the number of pages a chain's prices are split into.
const maxPageBits = 12

// page is one file of a chain's prices.
type page struct {
	key  string
	body []byte
}

// pageOf returns the page a token's price is in: the first bits of its
// address read as a number.
func pageOf(address []byte, bits uint32) uint32 {
	if bits == 0 {
		return 0
	}

	return (uint32(address[0])<<8 | uint32(address[1])) >> (16 - bits)
}

// priceFiles returns the files of a chain's prices at a time, the file
// that names the pages last, and the number of bits the pages are split
// by. One file holds everything as long as it stays within the size the
// kind aims at; otherwise the prices are split by ever more bits of the
// address until every page does.
func priceFiles(chain, now uint64, entries []*splitspb.Price) ([]page, uint32, error) {
	sort.Slice(entries, func(i, j int) bool {
		return bytes.Compare(entries[i].GetToken(), entries[j].GetToken()) < 0
	})

	target := files.LimitOf(files.KindPrices).Target

	for bits := uint32(0); bits <= maxPageBits; bits++ {
		out, fits, err := pagesAt(chain, now, entries, bits, target)
		if err != nil {
			return nil, 0, err
		}

		if fits {
			return out, bits, nil
		}
	}

	return nil, 0, fmt.Errorf("prices: the %d prices of chain %d do not fit %d pages",
		len(entries), chain, 1<<maxPageBits)
}

func pagesAt(chain, now uint64, entries []*splitspb.Price, bits uint32, target int) ([]page, bool, error) {
	first := files.PricesKey(chain)

	if bits == 0 {
		body, err := files.Encode(files.KindPrices, first, &splitspb.Prices{Time: now, Prices: entries})
		if err != nil {
			return nil, false, err
		}

		return []page{{key: first, body: body}}, len(body) <= target, nil
	}

	out := make([]page, 0, 1<<bits+1)
	rest := entries

	for n := uint32(0); n < 1<<bits; n++ {
		end := sort.Search(len(rest), func(i int) bool { return pageOf(rest[i].GetToken(), bits) > n })
		key := files.PricesPageKey(chain, n)

		body, err := files.Encode(files.KindPrices, key, &splitspb.Prices{Time: now, Prices: rest[:end]})
		if err != nil {
			return nil, false, err
		}

		if len(body) > target {
			return nil, false, nil
		}

		out = append(out, page{key: key, body: body})
		rest = rest[end:]
	}

	body, err := files.Encode(files.KindPrices, first, &splitspb.Prices{Time: now, PageBits: bits})
	if err != nil {
		return nil, false, err
	}

	return append(out, page{key: first, body: body}), true, nil
}
