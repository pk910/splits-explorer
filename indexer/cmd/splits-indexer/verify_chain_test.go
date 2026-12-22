package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"regexp"
	"testing"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/catalog"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/rpc/rpctest"
	"github.com/pk910/splits-explorer/indexer/splitspb"
	"github.com/pk910/splits-explorer/indexer/status"
	"github.com/pk910/splits-explorer/indexer/store"
	"github.com/pk910/splits-explorer/indexer/verify"
)

type noTokens struct{}

func (noTokens) Token(context.Context, []byte) (*splitspb.Token, error) { return nil, nil } //nolint:nilnil // nothing is known

// verifyChainStore writes a filesystem store of the xdai chain with one v1
// split and returns its directory, the split and the hash of its recipients.
func verifyChainStore(t *testing.T) (dir string, split, hash []byte) {
	t.Helper()

	ctx := context.Background()
	dir = t.TempDir()

	st, err := store.NewFS(dir)
	require.NoError(t, err)

	info, err := chain.ByName("xdai")
	require.NoError(t, err)

	split = bytes.Repeat([]byte{0xab}, 20)
	settings := &splitspb.Split{DistributorFee: []byte{0x27, 0x10}}
	members := []*splitspb.Member{
		{Address: bytes.Repeat([]byte{0x01}, 20), Index: 0, Share: []byte{0x07, 0xa1, 0x20}},
		{Address: bytes.Repeat([]byte{0x02}, 20), Index: 1, Share: []byte{0x07, 0xa1, 0x20}},
	}

	hash, err = verify.HashSplitV1(settings, members)
	require.NoError(t, err)

	file := ledger.New(info.ID, split, verify.Reader(st))
	file.SetInfo(&splitspb.Account{Type: splitspb.AccountType_ACCOUNT_TYPE_SPLIT})
	file.SetContract(settings)
	require.NoError(t, file.SetMembers(ctx, members))

	outputs, err := file.Files(ctx, noTokens{}, nil)
	require.NoError(t, err)

	known := catalog.New(info.ID)
	known.AddContract(&splitspb.Contract{Address: split, Type: splitspb.AccountType_ACCOUNT_TYPE_SPLIT})

	listed, err := known.Files()
	require.NoError(t, err)

	for _, output := range append(outputs, listed...) {
		_, err := st.Put(ctx, output.Key, output.Body, store.PutOptions{})
		require.NoError(t, err)
	}

	cursor, err := status.EncodeCursor(&status.Cursor{Block: 500, Catalog: known.Size()})
	require.NoError(t, err)

	_, err = st.Put(ctx, files.CursorKey(info.ID), cursor, store.PutOptions{})
	require.NoError(t, err)

	return dir, split, hash
}

// verifyChainNode is a node of the xdai chain whose SplitMain answers every
// getHash with the given hash.
func verifyChainNode(t *testing.T, hash []byte) *rpctest.Server {
	t.Helper()

	return rpctest.NewServer(t, func(method string, _ []json.RawMessage) (any, *rpctest.Error) {
		switch method {
		case "eth_chainId":
			return "0x64", nil
		case "eth_getBlockByNumber":
			return map[string]any{"number": "0x258", "timestamp": "0x1"}, nil
		case "eth_call":
			return "0x" + hex.EncodeToString(hash), nil
		case "eth_getLogs":
			return []any{}, nil
		default:
			return nil, &rpctest.Error{Code: -32601, Message: "method not found"}
		}
	})
}

func runVerifyChain(t *testing.T, args ...string) (string, error) {
	t.Helper()

	log := logrus.New()
	log.SetOutput(io.Discard)

	var out bytes.Buffer

	root := newRootCommand(log)
	root.SetOut(&out)
	root.SetErr(io.Discard)
	root.SetArgs(append([]string{"verify", "chain"}, args...))

	err := root.ExecuteContext(context.Background())

	// The header is a table whose column width depends on its rows.
	return regexp.MustCompile(` {2,}`).ReplaceAllString(out.String(), "  "), err
}

func TestVerifyChainCommand(t *testing.T) {
	dir, split, hash := verifyChainStore(t)

	wrong := bytes.Repeat([]byte{0xee}, 32)

	tests := []struct {
		name        string
		chainHash   []byte
		unexplained bool
	}{
		{name: "store and chain agree", chainHash: hash},
		{name: "the chain holds another hash", chainHash: wrong, unexplained: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			node := verifyChainNode(t, test.chainHash)

			configPath := writeFile(t, "c.yaml", "store:\n  type: fs\n  path: "+dir+
				"\nchains:\n  xdai:\n    rpc: [{ url: \""+node.URL()+"\" }]\n    requestsPerSecond: -1\n")

			out, err := runVerifyChain(t, "--config", configPath, "--chain", "xdai", "--seed", "3")

			assert.Contains(t, out, "chain  xdai (100)")
			assert.Contains(t, out, "seed  3")
			assert.Contains(t, out, "store cursor  block 500")
			assert.Contains(t, out, "chain latest  block 600")
			assert.NotContains(t, out, node.URL())

			if !test.unexplained {
				require.NoError(t, err)
				assert.Contains(t, out, "unexplained differences: 0")

				return
			}

			require.ErrorIs(t, err, errUnexplained)
			assert.Contains(t, out, "unexplained differences: 1")
			assert.Contains(t, out, "split hash v1 "+verify.HexAddr(split)+
				"\n  stored 0x"+hex.EncodeToString(hash)+
				"\n  chain  0x"+hex.EncodeToString(wrong)+"\n")
		})
	}
}

func TestVerifyChainCommandArguments(t *testing.T) {
	dir, _, hash := verifyChainStore(t)
	node := verifyChainNode(t, hash)

	configPath := writeFile(t, "c.yaml", "store:\n  type: fs\n  path: "+dir+
		"\nchains:\n  xdai:\n    rpc: [{ url: \""+node.URL()+"\" }]\n")

	// The same node configured for bsc: its chain id does not match.
	bscPath := writeFile(t, "c.yaml", "store:\n  type: fs\n  path: "+dir+
		"\nchains:\n  bsc:\n    rpc: [{ url: \""+node.URL()+"\" }]\n")

	tests := []struct {
		name string
		args []string
		want string
	}{
		{"no chain", []string{"--config", configPath}, `required flag(s) "chain" not set`},
		{"unknown chain", []string{"--config", configPath, "--chain", "nowhere"}, "nowhere"},
		{"no configuration", []string{"--chain", "xdai"}, "no configuration file"},
		// Holesky was imported once and has no contracts to ask.
		{"frozen chain", []string{"--config", configPath, "--chain", "holesky"}, "holesky"},
		{"another chain's node", []string{"--config", bscPath, "--chain", "bsc"}, "serves chain 100"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := runVerifyChain(t, test.args...)
			require.Error(t, err)
			assert.Contains(t, err.Error(), test.want)
			assert.NotContains(t, err.Error(), node.URL())
		})
	}
}

// TestVerifyChainLive runs the check against a real store and real
// endpoints. It needs the network and is skipped unless
// SPX_VERIFY_CHAIN_CONFIG names a configuration file:
//
//	SPX_VERIFY_CHAIN_CONFIG=<file> SPX_VERIFY_CHAIN=xdai \
//	    go test ./cmd/splits-indexer -run TestVerifyChainLive -v -timeout 30m
//
// The chain defaults to xdai, the sample to 20 (SPX_VERIFY_CHAIN_SAMPLE). It
// only reads.
func TestVerifyChainLive(t *testing.T) {
	configPath := os.Getenv("SPX_VERIFY_CHAIN_CONFIG")
	if configPath == "" {
		t.Skip("set SPX_VERIFY_CHAIN_CONFIG to check a real store against real endpoints")
	}

	chainName := os.Getenv("SPX_VERIFY_CHAIN")
	if chainName == "" {
		chainName = "xdai"
	}

	sample := os.Getenv("SPX_VERIFY_CHAIN_SAMPLE")
	if sample == "" {
		sample = "20"
	}

	out, err := runVerifyChain(t, "--config", configPath, "--chain", chainName, "--sample", sample)

	t.Log("\n" + out)
	require.NoError(t, err)
}
