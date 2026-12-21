package abi

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func loadLogFixtures(t *testing.T) []fixtureLog {
	t.Helper()

	raw, err := os.ReadFile(logFixtures)
	require.NoError(t, err)

	var fixtures []fixtureLog
	require.NoError(t, json.Unmarshal(raw, &fixtures))

	return fixtures
}

func (f *fixtureLog) decode(t *testing.T) (*Event, Args) {
	t.Helper()

	parsed, err := Embedded(f.ABI)
	require.NoError(t, err)

	topics := make([][]byte, 0, len(f.Topics))
	for _, topic := range f.Topics {
		topics = append(topics, unhex(t, topic))
	}

	event, ok := parsed.EventByTopic(topics[0])
	require.True(t, ok)
	require.Equal(t, f.Event, event.Signature)

	args, err := event.Decode(topics, unhex(t, f.Data))
	require.NoError(t, err)

	return event, args
}

// render prints a decoded value in a stable, readable form.
func render(value any) string {
	switch typed := value.(type) {
	case []byte:
		return "0x" + hex.EncodeToString(typed)
	case *big.Int:
		return typed.String()
	case []any:
		parts := make([]string, 0, len(typed))
		for _, item := range typed {
			parts = append(parts, render(item))
		}

		return "[" + strings.Join(parts, " ") + "]"
	default:
		return fmt.Sprint(typed)
	}
}

// TestRecordedLogs decodes logs recorded from Ethereum mainnet and Base and
// checks the result independently of the decoder: encoding the decoded
// values again must give the bytes the chain produced.
func TestRecordedLogs(t *testing.T) {
	fixtures := loadLogFixtures(t)
	require.GreaterOrEqual(t, len(fixtures), 40)

	seen := make(map[string]bool, len(fixtures))

	for i := range fixtures {
		fixture := &fixtures[i]
		seen[fixture.Event] = true

		t.Run(fmt.Sprintf("%s/%s/%d-%d", fixture.Chain, fixture.ABI, fixture.Block, fixture.LogIndex), func(t *testing.T) {
			require.NotContains(t, fixture.Address+fixture.Data+fixture.TxHash, "http")

			event, args := fixture.decode(t)
			require.Equal(t, len(event.Inputs), args.Len())

			plainTypes := make([]*abiType, 0, len(event.Inputs))
			plainValues := make([]any, 0, len(event.Inputs))
			topic := 1

			for j, input := range event.Inputs {
				if !input.Indexed {
					plainTypes = append(plainTypes, input.typ)
					plainValues = append(plainValues, args.At(j))

					continue
				}

				if input.typ.elementary() {
					encoded, err := encodeValue(input.typ, args.At(j))
					require.NoError(t, err)
					assert.Equal(t, strings.TrimPrefix(fixture.Topics[topic], "0x"), hex.EncodeToString(encoded))
				}

				topic++
			}

			encoded, err := encodeSequence(plainTypes, plainValues)
			require.NoError(t, err)
			assert.Equal(t, strings.TrimPrefix(fixture.Data, "0x"), hex.EncodeToString(encoded))
		})
	}

	// Every kind of argument the handlers meet is covered by a real log.
	for _, signature := range []string{
		"CreateSplit(address)",
		"CreateSplit(address,address[],uint32[],uint32,address)",
		"Withdrawal(address,uint256,address[],uint256[])",
		"Transfer(address,address,address,uint256,uint256)",
		"WithdrawConfigUpdated(address,(uint16,bool))",
		sigSplitCreated, sigCreatedNonce, sigCreatedSalt, sigSplitUpdated, sigExecCalls,
		"CreateSwapper(address,(address,bool,address,address,address,uint32,((address,address),uint32)[]))",
		"CreateUniV3Oracle(address,(address,bool,uint32,((address,address),(address,uint32))[]))",
		"CreateChainlinkOracle(address,(address,bool,((address,address),(bytes,bool))[]))",
		"Flash(address,address,((address,address),uint128,bytes)[],address,uint256[],uint256)",
		"CreateWaterfallModule(address,address,address,address[],uint256[])",
	} {
		assert.True(t, seen[signature], "no recorded log of %s", signature)
	}
}

// TestRecordedLogValues pins the decoded values of some recorded logs.
func TestRecordedLogValues(t *testing.T) {
	fixtures := loadLogFixtures(t)

	if os.Getenv("SPX_PRINT_FIXTURES") != "" {
		for i := range fixtures {
			_, args := fixtures[i].decode(t)
			t.Logf("%s %d-%d %s\n    %s", fixtures[i].Chain, fixtures[i].Block, fixtures[i].LogIndex,
				fixtures[i].Event, render(args.values))
		}
	}

	for _, test := range recordedValues {
		t.Run(fmt.Sprintf("%s/%d-%d", test.chain, test.block, test.logIndex), func(t *testing.T) {
			for i := range fixtures {
				fixture := &fixtures[i]
				if fixture.Chain != test.chain || fixture.Block != test.block || fixture.LogIndex != test.logIndex {
					continue
				}

				_, args := fixture.decode(t)
				assert.Equal(t, test.want, render(args.values))

				return
			}

			t.Fatal("fixture not found")
		})
	}
}

// The values were read off the decoded fixtures and checked for sense by
// hand: the allocations of a split add up to its total, a warehouse token id
// is the token's address as a number, and so on.
var recordedValues = []struct {
	chain    string
	block    uint64
	logIndex uint64
	want     string
}{
	{"mainnet", 26632726, 108, "[0xd36ecb072150adb69776247279e6000e1e06df3c 181800000000000 " +
		"[0xc02aaa39b223fe8d0a0e5c4f27ead9083c756cc2] [74137500000000]]"},
	{"mainnet", 26631960, 275, "[0x4a04be8307b2d60ae460217f181fbad17d5d4f3b 121383489915000 [] []]"},
	{"mainnet", 26552018, 66, "[0x0f8f90f4a73582f393450cf76697b772f4e45334]"},
	{"mainnet", 26628394, 99, "[0x3c9447656bd4872ee4f26911bf285f528a30d9e4 [0 true]]"},
	{"mainnet", 26637107, 262, "[0xaf18bf080e38a78b1f1bcab36e29be447e5499c6 " +
		"[[0x3e0914fc2b3b67a476142020b7d6990d01ad234e 0x7c671ea474e283ff2642708559c922860d6b25de " +
		"0x99469aa9c7b83f16349c77f5cc7b629fbc2617a1] [499500 499500 1000] 1000000 100] " +
		"0xa1151fbe3e7240b5e15c29a8f991310166f25e13 0x0000000000000000000000000000000000000000 0]"},
	{"mainnet", 25086856, 553, "[0x56901b7f04d39ebca57d0cbf78032510a385ffb4 " +
		"[[0x519b8ab55ae2a18b57ce2cff382d9342e2f1d1ea 0x036f3d03c1ccdde1878f01607922ea12110ee9bd] " +
		"[500 250] 750 0] 0x0000000000000000000000000000000000000000 " +
		"0x000000000ef75c77f6bd0b2ee166501fbbdb40c8 " +
		"0x02f518c529a0002e505000795d00c500eb00534a000000000000000000000000]"},
	{"mainnet", 26356724, 274, "[0x502750d46c80b7972a511cf2b564db43409ae6ee " +
		"[0x02d2e05261b4a802945280a498a1a33305284e44 true 0x720fb0c2f5f02adf3d0734b0284aa8f8a920d3f9 " +
		"0xa0b86991c6218b36c1d19d4a2e9eb0ce3606eb48 0x7fbda9cb72f5302cd3c916f054d781b3bc325f49 1000000 []]]"},
	{"mainnet", 22444432, 378, "[0xd572a00258a44227ba51143f3cf19fb9fd86d293 " +
		"[0xc8ef823f4f154415bc4931071f53c61b4f979152 false 1800 " +
		"[[[0x0000000000000000000000000000000000000000 0x7dd9c5cba05e151c895fde1cf355c9a1d5da6429] " +
		"[0x531b6a4b3f962208ea8ed5268c642c84bb29be0b 0]]]]]"},
	{"mainnet", 26617923, 619, "[0xf8bb149f9525875fa47b8cc632d368eb600faba3 " +
		"0xd0647614beb4a003095596826116f43d8461af5e " +
		"[[[0xdac17f958d2ee523a2206206994597c13d831ec7 0x0000000000000000000000000000000000000000] " +
		"5324362 0x]] 0x0000000000000000000000000000000000000000 [3601533104671645] 0]"},
	{"mainnet", 26637819, 230, "[0xcb03a699ca756b8854d1311fc7b6b963b2fa553d " +
		"0xcb03a699ca756b8854d1311fc7b6b963b2fa553d 0x714e6b1d937342e8954dd25b5fd271a039a5e93f " +
		"927683124474057867185944278230226641012624614098 337499999999999999999]"},
	{"base", 69809148, 23, "[0x787df472c99edda660815b755a2889ca9b8cb5da " +
		"[0x8e99bdabe7c6f7fb1d399853a4385d2e2a069de0 0xec66fa769ca744caeb62ac017c33494822b77bd6] " +
		"[800000 200000] 0 0x0000000000000000000000000000000000000000]"},
	{"base", 70886217, 116, "[[[0xd5544d88083b40adb75a4d88c1947e7288373815 " +
		"0x294b096df4ca72b95fc8a745dde456994dc120c1] [100000 10000] 110000 0]]"},
}
