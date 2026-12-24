// Package catalog is what the indexer keeps about a chain for itself: the
// contracts it follows and what it knows about tokens. The files are under
// the private prefix of the chain; browsers never read them.
//
// Both lists only grow. They are stored as numbered chunks of which the
// last is rewritten whole when entries are added; a later entry for an
// address replaces an earlier one.
package catalog

import (
	"bytes"
	"context"
	"fmt"
	"sort"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

// ChunkEntries is the number of entries in a chunk of either list.
const ChunkEntries = 5000

// Size says how many chunks each list has. It is kept with the chain's
// cursor, so that loading needs no listing of keys.
type Size struct {
	ContractChunks uint32 `json:"contractChunks"`
	TokenChunks    uint32 `json:"tokenChunks"`
}

// Catalog is the contracts and tokens of one chain. It is used by one
// goroutine.
type Catalog struct {
	chain uint64

	contracts     map[string]*splitspb.Contract
	contractOrder []*splitspb.Contract
	// contractsStored is the number of entries the stored chunks hold.
	contractsStored int

	tokens       map[string]*splitspb.Token
	tokenOrder   []*splitspb.Token
	tokensStored int

	// native is the chain's own currency, which the protocol names by the
	// zero address. No contract answers for it, so it is not looked up and
	// not stored: the chain's configuration says what it is.
	native *splitspb.Token

	// list is the public list of the tokens, once it was compared with
	// the store.
	list *tokenList

	// lists is what the public lists of the contracts reflect, once the
	// store was asked.
	lists *contractLists

	// read is when this process last read what a token says of itself,
	// by address.
	read map[string]time.Time
}

// NativeToken returns the token entry of a chain's own currency: the zero
// address with the given symbol and decimals.
func NativeToken(symbol string, decimals uint8) *splitspb.Token {
	places := int32(decimals)

	return &splitspb.Token{Address: make([]byte, 20), Symbol: &symbol, Decimals: &places}
}

// SetNative tells the catalog the chain's own currency. Token then answers
// for the zero address with it.
func (c *Catalog) SetNative(symbol string, decimals uint8) {
	c.native = NativeToken(symbol, decimals)
}

func zeroAddress(address []byte) bool {
	for _, b := range address {
		if b != 0 {
			return false
		}
	}

	return len(address) == 20
}

// New returns the catalog of a chain that has no files.
func New(chain uint64) *Catalog {
	return &Catalog{
		chain:     chain,
		contracts: make(map[string]*splitspb.Contract, 1024),
		tokens:    make(map[string]*splitspb.Token, 256),
	}
}

// Load reads the catalog of a chain.
func Load(ctx context.Context, reader ledger.Reader, chain uint64, size Size) (*Catalog, error) {
	catalog := New(chain)

	read := func(kind files.Kind, key string, message proto.Message) error {
		file, found, err := reader.Read(ctx, key)
		if err != nil {
			return fmt.Errorf("catalog: read %s: %w", key, err)
		}

		if !found {
			return fmt.Errorf("catalog: %s is missing", key)
		}

		if err := files.Decode(kind, file, message); err != nil {
			return fmt.Errorf("catalog: %s: %w", key, err)
		}

		return nil
	}

	for n := uint32(0); n < size.ContractChunks; n++ {
		var chunk splitspb.ContractsChunk
		if err := read(files.KindContracts, files.ContractsKey(chain, n), &chunk); err != nil {
			return nil, err
		}

		for _, contract := range chunk.GetContracts() {
			catalog.AddContract(contract)
		}
	}

	for n := uint32(0); n < size.TokenChunks; n++ {
		var chunk splitspb.TokensChunk
		if err := read(files.KindTokens, files.TokensKey(chain, n), &chunk); err != nil {
			return nil, err
		}

		for _, token := range chunk.GetTokens() {
			catalog.SetToken(token)
		}
	}

	catalog.contractsStored = len(catalog.contractOrder)
	catalog.tokensStored = len(catalog.tokenOrder)

	return catalog, nil
}

// Contract returns the entry of a followed contract.
func (c *Catalog) Contract(address []byte) (*splitspb.Contract, bool) {
	contract, ok := c.contracts[string(address)]

	return contract, ok
}

// Contracts returns every followed contract, ordered by address.
func (c *Catalog) Contracts() []*splitspb.Contract {
	out := make([]*splitspb.Contract, 0, len(c.contracts))
	for _, contract := range c.contracts {
		out = append(out, contract)
	}

	sort.Slice(out, func(i, j int) bool { return bytes.Compare(out[i].GetAddress(), out[j].GetAddress()) < 0 })

	return out
}

// AddContract adds a contract, or replaces the entry of its address. An
// entry equal to the stored one is not added again.
func (c *Catalog) AddContract(contract *splitspb.Contract) {
	if proto.Equal(c.contracts[string(contract.GetAddress())], contract) {
		return
	}

	c.contracts[string(contract.GetAddress())] = contract
	c.contractOrder = append(c.contractOrder, contract)
}

// Token returns what is known about a token: symbol and decimals where the
// token contract answered. ok is false for a token that was never looked
// up.
func (c *Catalog) Token(address []byte) (*splitspb.Token, bool) {
	if c.native != nil && zeroAddress(address) {
		return c.native, true
	}

	token, ok := c.tokens[string(address)]

	return token, ok
}

// MaxSymbol is the number of characters of a token's symbol the catalog
// keeps. A token may answer symbol() with anything, thousands of characters
// included, and every file that mentions the token carries its symbol: a
// few such tokens would take the head of an address over the size a head
// may have, and the chain could not write it. A longer symbol is kept by
// its beginning, followed by an ellipsis.
const MaxSymbol = 32

// shortSymbol returns a token whose symbol is no longer than MaxSymbol: the
// token itself where it is not.
func shortSymbol(token *splitspb.Token) *splitspb.Token {
	symbol := []rune(token.GetSymbol())
	if len(symbol) <= MaxSymbol {
		return token
	}

	short := string(symbol[:MaxSymbol]) + "…"

	return &splitspb.Token{Address: token.GetAddress(), Symbol: &short, Decimals: token.Decimals}
}

// RereadTokenAfter is how long what a token says of itself is taken as
// read. Tokens are renamed now and then, and a symbol read once would
// stay for good.
const RereadTokenAfter = 30 * 24 * time.Hour

// TokenRead notes that what a token says of itself was read from the chain
// just now.
func (c *Catalog) TokenRead(address []byte) {
	if c.read == nil {
		c.read = make(map[string]time.Time, 64)
	}

	c.read[string(address)] = time.Now()
}

// TokenDue reports whether a token should be read from the chain again: it
// was not read by this process, or longer ago than RereadTokenAfter. The
// native token is never due: no contract answers for it.
func (c *Catalog) TokenDue(address []byte) bool {
	if zeroAddress(address) {
		return false
	}

	read, ok := c.read[string(address)]

	return !ok || time.Since(read) >= RereadTokenAfter
}

// SetToken records what is known about a token.
func (c *Catalog) SetToken(token *splitspb.Token) {
	token = shortSymbol(token)

	if proto.Equal(c.tokens[string(token.GetAddress())], token) {
		return
	}

	c.tokens[string(token.GetAddress())] = token
	c.tokenOrder = append(c.tokenOrder, token)
}

// Size returns the number of chunks of each list, counting what Files will
// write.
func (c *Catalog) Size() Size {
	return Size{
		ContractChunks: chunksOf(len(c.contractOrder)),
		TokenChunks:    chunksOf(len(c.tokenOrder)),
	}
}

// Changed reports whether entries were added since the catalog was loaded
// or Files was called.
func (c *Catalog) Changed() bool {
	return len(c.contractOrder) != c.contractsStored || len(c.tokenOrder) != c.tokensStored
}

func chunksOf(entries int) uint32 {
	return uint32((entries + ChunkEntries - 1) / ChunkEntries)
}

// Files returns the chunks that have to be written for the entries added
// since the catalog was loaded.
func (c *Catalog) Files() ([]ledger.Output, error) {
	var out []ledger.Output

	for n := c.contractsStored / ChunkEntries; n*ChunkEntries < len(c.contractOrder) &&
		len(c.contractOrder) != c.contractsStored; n++ {
		key := files.ContractsKey(c.chain, uint32(n))

		body, err := files.Encode(files.KindContracts, key, &splitspb.ContractsChunk{
			Contracts: c.contractOrder[n*ChunkEntries : min((n+1)*ChunkEntries, len(c.contractOrder))],
		})
		if err != nil {
			return nil, err
		}

		out = append(out, ledger.Output{Key: key, Kind: files.KindContracts, Body: body})
	}

	for n := c.tokensStored / ChunkEntries; n*ChunkEntries < len(c.tokenOrder) &&
		len(c.tokenOrder) != c.tokensStored; n++ {
		key := files.TokensKey(c.chain, uint32(n))

		body, err := files.Encode(files.KindTokens, key, &splitspb.TokensChunk{
			Tokens: c.tokenOrder[n*ChunkEntries : min((n+1)*ChunkEntries, len(c.tokenOrder))],
		})
		if err != nil {
			return nil, err
		}

		out = append(out, ledger.Output{Key: key, Kind: files.KindTokens, Body: body})
	}

	c.contractsStored = len(c.contractOrder)
	c.tokensStored = len(c.tokenOrder)

	return out, nil
}
