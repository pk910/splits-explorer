package copies

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/spxpb"
)

// TestStoredTypesFollowFill checks, for every kind of contract record, that
// storedTypes reads back what Fill wrote, address by address in the order of
// Named.
func TestStoredTypesFollowFill(t *testing.T) {
	address := func(n byte) []byte {
		out := make([]byte, addressSize)
		out[addressSize-1] = n

		return out
	}

	tests := []struct {
		name   string
		record *spxpb.StateRecord
	}{
		{"split", &spxpb.StateRecord{Record: &spxpb.StateRecord_Split{Split: &spxpb.Split{
			Controller: address(1), PendingController: address(2),
			Recipients: []*spxpb.Recipient{{Account: address(3)}, {Account: address(4)}},
		}}}},
		{"waterfall", &spxpb.StateRecord{Record: &spxpb.StateRecord_Waterfall{Waterfall: &spxpb.Waterfall{
			NonWaterfallRecipient: address(1),
			Tranches:              []*spxpb.Tranche{{Recipient: address(2)}, {Recipient: address(3)}},
		}}}},
		{"vesting", &spxpb.StateRecord{Record: &spxpb.StateRecord_Vesting{Vesting: &spxpb.Vesting{
			Beneficiary: address(1),
		}}}},
		{"liquid split", &spxpb.StateRecord{Record: &spxpb.StateRecord_LiquidSplit{
			LiquidSplit: &spxpb.LiquidSplit{
				Holders: []*spxpb.Holder{{Account: address(1)}, {Account: address(2)}},
			},
		}}},
		{"swapper", &spxpb.StateRecord{Record: &spxpb.StateRecord_Swapper{Swapper: &spxpb.Swapper{
			Owner: address(1), Beneficiary: address(2),
		}}}},
		{"pass-through wallet", &spxpb.StateRecord{Record: &spxpb.StateRecord_PassThroughWallet{
			PassThroughWallet: &spxpb.PassThroughWallet{Owner: address(1), PassThroughAccount: address(2)},
		}}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// Every address gets a type of its own.
			Fill(test.record, func(named []byte) spxpb.AccountType {
				return spxpb.AccountType(named[addressSize-1])
			})

			named, types := Named(test.record), storedTypes(test.record)
			require.Len(t, types, len(named))
			require.NotEmpty(t, named)

			for i := range named {
				assert.Equal(t, spxpb.AccountType(named[i][addressSize-1]), types[i], "address %d", i)
			}
		})
	}
}
