package files

import (
	"bytes"
	"crypto/sha256"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/splitspb"
)

func address(n byte) []byte {
	out := make([]byte, 20)
	out[19] = n

	return out
}

func TestEncodeDecode(t *testing.T) {
	head := &splitspb.Head{
		Account: &splitspb.Account{Type: splitspb.AccountType_ACCOUNT_TYPE_SPLIT, CreatedBlock: 7},
		Tokens:  []*splitspb.Token{{Address: address(1)}},
		Activity: &splitspb.Activity{Next: 1, Lines: []*splitspb.Line{{
			Kind: splitspb.EventKind_EVENT_KIND_SPLIT_SET, Block: 7, Count: 2,
		}}},
	}

	file, err := Encode(KindHead, "v1/1/a/x", head)
	require.NoError(t, err)
	assert.Equal(t, []byte{'S', 'X', 1, 1}, file[:4])

	again, err := Encode(KindHead, "v1/1/a/x", head)
	require.NoError(t, err)
	assert.Equal(t, file, again, "the same message gives the same bytes")

	kind, err := KindOf(file)
	require.NoError(t, err)
	assert.Equal(t, KindHead, kind)

	var read splitspb.Head
	require.NoError(t, Decode(KindHead, file, &read))
	assert.Equal(t, uint64(7), read.GetAccount().GetCreatedBlock())
	assert.Equal(t, uint32(2), read.GetActivity().GetLines()[0].GetCount())

	require.ErrorIs(t, Decode(KindDetail, file, &splitspb.Detail{}), ErrMalformed)
	require.ErrorIs(t, Decode(KindHead, file[:3], &read), ErrMalformed)
	require.ErrorIs(t, Decode(KindHead, append([]byte{'S', 'X', 1, 2}, file[4:]...), &read), ErrMalformed)
	require.ErrorIs(t, Decode(KindHead, append(bytes.Clone(file[:4]), 0xff, 0xff), &read), ErrMalformed)
}

// A file above the hard limit of its kind is refused, and the error names
// the key and the size.
func TestAFileAboveItsLimitIsEncodedAndSaidToBeOversized(t *testing.T) {
	// Hashes do not compress.
	head := &splitspb.Head{Activity: &splitspb.Activity{}}

	for i := 0; len(head.Activity.Lines) < 2200; i++ {
		sum := sha256.Sum256([]byte{byte(i), byte(i >> 8)})
		head.Activity.Lines = append(head.Activity.Lines, &splitspb.Line{TxHash: sum[:]})
	}

	big, err := Encode(KindHead, "v1/1/a/big", head)
	require.NoError(t, err)
	assert.True(t, Oversized(KindHead, len(big)))
	assert.False(t, Oversized(KindActivityChunk, len(big)), "a chunk may be larger")
	assert.False(t, Oversized(KindContracts, 1<<30), "the indexer's own files have no limit")

	// It is read like any file.
	var back splitspb.Head
	require.NoError(t, Decode(KindHead, big, &back))
	assert.Len(t, back.GetActivity().GetLines(), 2200)

	// The same lines fit a chunk, whose limit is higher.
	_, err = Encode(KindActivityChunk, "v1/1/a/big/e/0", &splitspb.ActivityChunk{Lines: head.Activity.Lines})
	require.NoError(t, err)
}

func TestKeys(t *testing.T) {
	a := address(0xab)

	assert.Equal(t, "v1/status", StatusKey)
	assert.Equal(t, "v1/feed", GlobalFeedKey)
	assert.Equal(t, "v1/8453/a/00000000000000000000000000000000000000ab", HeadKey(8453, a))
	assert.Equal(t, HeadKey(1, a)+"/e/0", ActivityChunkKey(1, a, 0))
	assert.Equal(t, HeadKey(1, a)+"/ei", ActivityIndexKey(1, a))
	assert.Equal(t, HeadKey(1, a)+"/d/218711", DetailKey(1, a, 218711))
	assert.Equal(t, HeadKey(1, a)+"/m/3", MembersPageKey(1, a, 3))
	assert.Equal(t, HeadKey(1, a)+"/r/12", RelationsChunkKey(1, a, 12))
	assert.Equal(t, HeadKey(1, a)+"/t/1", TotalsPageKey(1, a, 1))
	assert.Equal(t, "v1/10/feed", FeedKey(10))
	assert.Equal(t, "v1/10/feed/4", FeedChunkKey(10, 4))
	assert.Equal(t, "v1/10/x/cursor", CursorKey(10))
	assert.Equal(t, "v1/10/x/contracts/0", ContractsKey(10, 0))
	assert.Equal(t, "v1/10/x/tokens/2", TokensKey(10, 2))
	assert.Equal(t, "v1/10/x/j/77", JournalKey(10, 77))
	assert.Equal(t, "v1/10/c/all", ContractListKey(10, "all"))
	assert.Equal(t, "v1/10/c/vesting/3", ContractPageKey(10, "vesting", 3))
	assert.Equal(t, "v1/10/x/lists", ContractListStateKey(10))
	assert.True(t, IsPrivate(ContractListStateKey(10)))
	assert.False(t, IsPrivate(ContractListKey(10, "all")))

	assert.True(t, IsPrivate(JournalKey(10, 77)))
	assert.True(t, IsPrivate(CursorKey(10)))
	assert.False(t, IsPrivate(HeadKey(10, a)))
	assert.False(t, IsPrivate(FeedKey(10)))
	assert.False(t, IsPrivate(StatusKey))

	for _, kind := range Kinds() {
		assert.NotZero(t, LimitOf(kind).Hard, kind.String())
	}

	assert.Zero(t, LimitOf(KindJournal).Hard)
}
