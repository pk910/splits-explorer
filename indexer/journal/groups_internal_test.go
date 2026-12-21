package journal

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/pk910/splits-explorer/indexer/ledger"
)

func TestApplyGroups(t *testing.T) {
	keys := []string{
		"v1/1/a/aa/e/0",
		"v1/1/a/aa/d/7",
		"v1/1/a/aa",
		"v1/1/a/ab",
		"v1/1/a/ac/m/0", // its head is not part of the batch
		"v1/1/feed/3",
		"v1/1/feed",
		"v1/1/x/contracts/0",
		"v1/1/a/aab", // shares a prefix with aa, but is not below it
	}

	batch := make([]ledger.Output, 0, len(keys))
	for _, key := range keys {
		batch = append(batch, ledger.Output{Key: key})
	}

	assert.Equal(t, [][]int{{0, 1, 2}, {3}, {4}, {5, 6}, {7}, {8}}, applyGroups(batch))
	assert.Empty(t, applyGroups(nil))
}
