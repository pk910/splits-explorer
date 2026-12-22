package journal

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/ledger"
)

func TestApplyStages(t *testing.T) {
	batch := []ledger.Output{
		{Key: "v1/1/a/aa/t/0", Kind: files.KindTotalsPage},     // 0
		{Key: "v1/1/a/aa/e/0", Kind: files.KindActivityChunk},  // 1
		{Key: "v1/1/a/aa/e/1", Kind: files.KindActivityChunk},  // 2
		{Key: "v1/1/a/aa/ei", Kind: files.KindActivityIndex},   // 3
		{Key: "v1/1/a/aa/d/7", Kind: files.KindDetail},         // 4
		{Key: "v1/1/a/aa/d/8", Kind: files.KindDetail},         // 5
		{Key: "v1/1/a/aa/d/9", Kind: files.KindDetail},         // 6
		{Key: "v1/1/a/aa", Kind: files.KindHead},               // 7
		{Key: "v1/1/a/ab/d/0", Kind: files.KindDetail},         // 8
		{Key: "v1/1/a/ab", Kind: files.KindHead},               // 9
		{Key: "v1/1/a/ac/m/0", Kind: files.KindMembersPage},    // 10: its head is not part of the batch
		{Key: "v1/1/a/ac/m/1", Kind: files.KindMembersPage},    // 11
		{Key: "v1/1/feed/3", Kind: files.KindFeedChunk},        // 12
		{Key: "v1/1/feed", Kind: files.KindFeed},               // 13
		{Key: "v1/1/x/contracts/0", Kind: files.KindContracts}, // 14
		{Key: "v1/1/a/aab", Kind: files.KindHead},              // 15: shares a prefix with aa, is not below it
	}

	assert.Equal(t, [][]int{
		{0, 8, 10, 11, 12, 14, 15},
		{1, 2, 9, 13},
		{3},
		{4, 5, 6},
		{7},
	}, applyStages(batch))
	assert.Empty(t, applyStages(nil))
}

func TestApplyStagesKeepTheOrderOfAKeyWrittenTwice(t *testing.T) {
	batch := []ledger.Output{
		{Key: "v1/1/a/aa/m/0", Kind: files.KindMembersPage},
		{Key: "v1/1/a/aa/m/1", Kind: files.KindMembersPage},
		{Key: "v1/1/a/aa/m/0", Kind: files.KindMembersPage, Remove: true},
		{Key: "v1/1/a/aa", Kind: files.KindHead},
	}

	assert.Equal(t, [][]int{{0, 1}, {2}, {3}}, applyStages(batch))
}

// The packs of details are written before every file that may hold a line
// pointing into them.
func TestApplyStagesWritePacksFirst(t *testing.T) {
	batch := []ledger.Output{
		{Key: "v1/1/p/9/0", Kind: files.KindDetailPack},
		{Key: "v1/1/p/9/1", Kind: files.KindDetailPack},
		{Key: "v1/1/a/aa/e/0", Kind: files.KindActivityChunk},
		{Key: "v1/1/a/aa", Kind: files.KindHead},
		{Key: "v1/1/a/ab", Kind: files.KindHead},
		{Key: "v1/1/feed", Kind: files.KindFeed},
	}

	assert.Equal(t, [][]int{{0, 1}, {2, 4, 5}, {3}}, applyStages(batch))
}
