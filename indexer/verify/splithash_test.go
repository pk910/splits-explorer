package verify

import (
	"encoding/hex"
	"encoding/json"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/account"
	"github.com/pk910/splits-explorer/indexer/spxpb"
)

// recordedSplit is a real split as the store holds it, together with the
// hash the chain returned for it (SplitMain.getHash or the wallet's
// splitHash(), read on 2026-12-21). The files under testdata were recorded
// from the imported snapshot and the chains; they prove the encoders.
type recordedSplit struct {
	Chain      string `json:"chain"`
	Address    string `json:"address"`
	Type       string `json:"type"`
	Fee        string `json:"distributorFee"`
	Recipients []struct {
		Account    string `json:"account"`
		Allocation string `json:"allocation"`
	} `json:"recipients"`
	Hash string `json:"hash"`
}

func mustHex(t testing.TB, text string) []byte {
	t.Helper()

	raw, err := hex.DecodeString(strings.TrimPrefix(text, "0x"))
	require.NoError(t, err)

	return raw
}

func mustAmount(t testing.TB, text string) []byte {
	t.Helper()

	value, ok := new(big.Int).SetString(text, 10)
	require.True(t, ok, text)

	return account.AmountBytes(value)
}

func loadRecorded(t *testing.T, name string) []recordedSplit {
	t.Helper()

	data, err := os.ReadFile(filepath.Join("testdata", name))
	require.NoError(t, err)

	var out []recordedSplit

	require.NoError(t, json.Unmarshal(data, &out))
	require.NotEmpty(t, out)

	return out
}

// stored builds the split record of a recorded split. The recipients are
// put in reverse so that the encoders have to order them by idx.
func (r *recordedSplit) stored(t *testing.T) *spxpb.Split {
	t.Helper()

	split := &spxpb.Split{DistributorFee: mustAmount(t, r.Fee)}

	for i := len(r.Recipients) - 1; i >= 0; i-- {
		split.Recipients = append(split.Recipients, &spxpb.Recipient{
			Account:   mustHex(t, r.Recipients[i].Account),
			Idx:       uint32(i),
			Ownership: mustAmount(t, r.Recipients[i].Allocation),
		})
	}

	return split
}

func TestHashSplitRecorded(t *testing.T) {
	tests := []struct {
		file string
		hash func(*spxpb.Split) ([]byte, error)
	}{
		{"splits_v1.json", HashSplitV1},
		{"splits_v2.json", HashSplitV2},
	}

	for _, test := range tests {
		for _, recorded := range loadRecorded(t, test.file) {
			t.Run(recorded.Chain+"/"+recorded.Address, func(t *testing.T) {
				hash, err := test.hash(recorded.stored(t))
				require.NoError(t, err)
				assert.Equal(t, recorded.Hash, "0x"+hex.EncodeToString(hash))
			})
		}
	}
}

// The two generations hash differently: the hash of one never fits the
// other, so a split filed under the wrong generation cannot pass.
func TestHashSplitGenerationsDiffer(t *testing.T) {
	for _, recorded := range loadRecorded(t, "splits_v1.json") {
		hash, err := HashSplitV2(recorded.stored(t))
		require.NoError(t, err)
		assert.NotEqual(t, recorded.Hash, "0x"+hex.EncodeToString(hash))
	}
}

func TestHashSplitDependsOnEveryValue(t *testing.T) {
	recorded := loadRecorded(t, "splits_v2.json")[0]

	for _, hash := range []func(*spxpb.Split) ([]byte, error){HashSplitV1, HashSplitV2} {
		base, err := hash(recorded.stored(t))
		require.NoError(t, err)

		changes := map[string]func(*spxpb.Split){
			"fee":        func(s *spxpb.Split) { s.DistributorFee = []byte{0x01, 0x02} },
			"allocation": func(s *spxpb.Split) { s.Recipients[0].Ownership = []byte{0x07} },
			"account":    func(s *spxpb.Split) { s.Recipients[0].Account = make([]byte, 20) },
			"order": func(s *spxpb.Split) {
				s.Recipients[0].Idx, s.Recipients[1].Idx = s.Recipients[1].Idx, s.Recipients[0].Idx
			},
			"dropped": func(s *spxpb.Split) { s.Recipients = s.Recipients[1:] },
		}

		for name, change := range changes {
			split := recorded.stored(t)
			change(split)

			changed, err := hash(split)
			require.NoError(t, err, name)
			assert.NotEqual(t, base, changed, name)
		}
	}
}

func TestHashSplitRejectsImpossibleValues(t *testing.T) {
	wide := make([]byte, 33)
	wide[0] = 1

	tests := []struct {
		name  string
		split *spxpb.Split
		v1    bool
		v2    bool
	}{
		{
			name: "short address", v1: true, v2: true,
			split: &spxpb.Split{Recipients: []*spxpb.Recipient{{Account: []byte{1, 2, 3}}}},
		},
		{
			name: "allocation wider than uint32", v1: true,
			split: &spxpb.Split{Recipients: []*spxpb.Recipient{
				{Account: make([]byte, 20), Ownership: []byte{1, 0, 0, 0, 0}},
			}},
		},
		{
			name: "fee wider than uint32 and uint16", v1: true, v2: true,
			split: &spxpb.Split{DistributorFee: []byte{1, 0, 0, 0, 0}},
		},
		{
			name: "fee wider than uint16", v2: true,
			split: &spxpb.Split{DistributorFee: []byte{1, 0, 0}},
		},
		{
			name: "allocation wider than a word", v1: true, v2: true,
			split: &spxpb.Split{Recipients: []*spxpb.Recipient{
				{Account: make([]byte, 20), Ownership: wide},
			}},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := HashSplitV1(test.split)
			if test.v1 {
				require.ErrorIs(t, err, ErrSplitNotHashable)
			} else {
				require.NoError(t, err)
			}

			_, err = HashSplitV2(test.split)
			if test.v2 {
				require.ErrorIs(t, err, ErrSplitNotHashable)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

// An empty split still has a hash: the packed encoding is the four bytes of
// the fee, the v2 encoding is the struct with two empty arrays.
func TestHashSplitEmpty(t *testing.T) {
	v1, err := HashSplitV1(&spxpb.Split{})
	require.NoError(t, err)
	assert.Equal(t, "e8e77626586f73b955364c7b4bbf0bb7f7685ebd40e852b164633a4acbd3244c",
		hex.EncodeToString(v1), "keccak256 of four zero bytes")

	v2, err := HashSplitV2(&spxpb.Split{})
	require.NoError(t, err)
	assert.Len(t, v2, 32)
	assert.NotEqual(t, v1, v2)
}
