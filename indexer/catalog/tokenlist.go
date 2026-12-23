package catalog

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/splitspb"
	"github.com/pk910/splits-explorer/indexer/store"
)

// maxListSymbol is the number of characters of a symbol the list carries. A
// token may answer symbol() with anything, thousands of characters
// included; the list is read whole and shows one line per token.
const maxListSymbol = 32

// maxListBits bounds the number of pages a chain's token list is split
// into.
const maxListBits = 12

// tokenList is the public list of a chain's tokens as it was last compared
// with the store.
type tokenList struct {
	// tokens is the number of tokens the stored list was made from; -1
	// before the first comparison.
	tokens int
	// stored are the bodies the store holds, by key.
	stored map[string][]byte
	bits   uint32
}

// listFile is one file of the list.
type listFile struct {
	key  string
	body []byte
}

// listed returns every token of the chain in the order of their addresses,
// the native token included.
func (c *Catalog) listed() []*splitspb.Token {
	out := make([]*splitspb.Token, 0, len(c.tokens)+1)

	if c.native != nil {
		out = append(out, c.native)
	}

	for _, token := range c.tokens {
		if zeroAddress(token.GetAddress()) && c.native != nil {
			continue
		}

		// An address that stands for the native token is listed as what
		// it stands for.
		if c.native != nil && chain.IsNativeAlias(c.chain, token.GetAddress()) {
			token = &splitspb.Token{Address: token.GetAddress(), Symbol: c.native.Symbol, Decimals: c.native.Decimals}
		}

		if symbol := []rune(token.GetSymbol()); len(symbol) > maxListSymbol {
			short := string(symbol[:maxListSymbol]) + "…"
			token = &splitspb.Token{Address: token.GetAddress(), Symbol: &short, Decimals: token.Decimals}
		}

		out = append(out, token)
	}

	sort.Slice(out, func(i, j int) bool { return bytes.Compare(out[i].GetAddress(), out[j].GetAddress()) < 0 })

	return out
}

// listFiles returns the files of the token list, the file that names the
// pages last, and the number of bits the pages are split by. One file holds
// every token as long as it stays within the size the kind aims at;
// otherwise the tokens are split by ever more bits of the address until
// every page does.
func (c *Catalog) listFiles() ([]listFile, uint32, error) {
	tokens := c.listed()
	target := files.LimitOf(files.KindTokenList).Target
	count := uint32(len(tokens))
	first := files.TokenListKey(c.chain)

	for bits := uint32(0); bits <= maxListBits; bits++ {
		if bits == 0 {
			body, err := files.Encode(files.KindTokenList, first, &splitspb.Tokens{Count: count, Tokens: tokens})
			if err != nil && !errors.Is(err, files.ErrTooLarge) {
				return nil, 0, err
			}

			if err == nil && len(body) <= target {
				return []listFile{{key: first, body: body}}, 0, nil
			}

			continue
		}

		out := make([]listFile, 0, 1<<bits+1)
		rest := tokens
		fits := true

		for n := uint32(0); n < 1<<bits && fits; n++ {
			end := sort.Search(len(rest), func(i int) bool { return files.AddressPage(rest[i].GetAddress(), bits) > n })
			key := files.TokenListPageKey(c.chain, n)

			body, err := files.Encode(files.KindTokenList, key, &splitspb.Tokens{Count: count, Tokens: rest[:end]})
			if err != nil && !errors.Is(err, files.ErrTooLarge) {
				return nil, 0, err
			}

			if err != nil || len(body) > target {
				fits = false

				break
			}

			out = append(out, listFile{key: key, body: body})
			rest = rest[end:]
		}

		if !fits {
			continue
		}

		body, err := files.Encode(files.KindTokenList, first, &splitspb.Tokens{Count: count, PageBits: bits})
		if err != nil {
			return nil, 0, err
		}

		return append(out, listFile{key: first, body: body}), bits, nil
	}

	return nil, 0, fmt.Errorf("catalog: the %d tokens of chain %d do not fit %d pages", count, c.chain, 1<<maxListBits)
}

// SyncTokenList writes the files of the public token list that differ from
// what the store holds: all of them for a chain that has none, the pages a
// new token is in afterwards. It costs nothing while the catalog has the
// tokens the list was last made from.
//
// The list is no part of a batch: it is derived from the registry and
// written whole, so a write that is lost is made good by the next call.
func (c *Catalog) SyncTokenList(ctx context.Context, st store.Store) error {
	current := len(c.tokens)
	if c.native != nil {
		current++
	}

	if c.list != nil && c.list.tokens == current {
		return nil
	}

	// A chain that knows no token has no list.
	if current == 0 {
		return nil
	}

	wanted, bits, err := c.listFiles()
	if err != nil {
		return err
	}

	if c.list == nil {
		c.list = &tokenList{tokens: -1, stored: make(map[string][]byte, len(wanted))}

		// What the store holds now, and how it is split.
		for _, file := range wanted {
			body, _, err := st.Get(ctx, file.key)
			if err == nil {
				c.list.stored[file.key] = body
			} else if !errors.Is(err, store.ErrNotFound) {
				return fmt.Errorf("catalog: read %s: %w", file.key, err)
			}
		}

		var first splitspb.Tokens

		if body, _, err := st.Get(ctx, files.TokenListKey(c.chain)); err == nil {
			if files.Decode(files.KindTokenList, body, &first) == nil {
				c.list.bits = first.GetPageBits()
			}
		} else if !errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("catalog: read %s: %w", files.TokenListKey(c.chain), err)
		}
	}

	opts := store.PutOptions{Public: true, CacheControl: store.CacheList}

	// The pages come before the file that names them.
	for _, file := range wanted {
		if bytes.Equal(c.list.stored[file.key], file.body) {
			continue
		}

		if _, err := st.Put(ctx, file.key, file.body, opts); err != nil {
			return fmt.Errorf("catalog: write %s: %w", file.key, err)
		}

		c.list.stored[file.key] = file.body
	}

	// Pages that the list no longer names.
	for n := pagesAt(bits); n < pagesAt(c.list.bits); n++ {
		key := files.TokenListPageKey(c.chain, n)
		if err := st.Delete(ctx, key); err != nil {
			return fmt.Errorf("catalog: remove %s: %w", key, err)
		}

		delete(c.list.stored, key)
	}

	c.list.bits = bits
	c.list.tokens = current

	return nil
}

func pagesAt(bits uint32) uint32 {
	if bits == 0 {
		return 0
	}

	return 1 << bits
}
