package abi

import (
	"bufio"
	"encoding/hex"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func unhex(t *testing.T, text string) []byte {
	t.Helper()

	raw, err := hex.DecodeString(strings.TrimPrefix(text, "0x"))
	require.NoError(t, err)

	return raw
}

func TestKeccak256(t *testing.T) {
	tests := []struct {
		name  string
		parts []string
		want  string
	}{
		{"empty", nil, "c5d2460186f7233c927e7db2dcc703c0e500b653ca82273b7bfad8045d85a470"},
		{"empty part", []string{""}, "c5d2460186f7233c927e7db2dcc703c0e500b653ca82273b7bfad8045d85a470"},
		{
			"erc20 transfer event",
			[]string{"Transfer(address,address,uint256)"},
			"ddf252ad1be2c89b69c2b068fc378daa952ba7f163c4a11628f55a4df523b3ef",
		},
		{
			"concatenation",
			[]string{"Transfer(address,", "address,uint256)"},
			"ddf252ad1be2c89b69c2b068fc378daa952ba7f163c4a11628f55a4df523b3ef",
		},
		{"abc", []string{"abc"}, "4e03657aea45a94fc7d47ba826c8d667c0d1e6e33a64a036ec44f58fa12d6c45"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			parts := make([][]byte, 0, len(test.parts))
			for _, part := range test.parts {
				parts = append(parts, []byte(part))
			}

			assert.Equal(t, test.want, hex.EncodeToString(Keccak256(parts...)))
		})
	}
}

func TestEmbeddedSignatures(t *testing.T) {
	tests := []struct {
		abi       string
		signature string
		function  bool
		want      string // topic or selector
	}{
		{"ERC20", "Transfer(address,address,uint256)", false,
			"ddf252ad1be2c89b69c2b068fc378daa952ba7f163c4a11628f55a4df523b3ef"},
		{"ERC20", "Approval(address,address,uint256)", false,
			"8c5be1e5ebec7d5bd14f71427d1e84f3dd0314c0f7b2291e5b200ac8c7c3b925"},
		{"ERC20", "transfer(address,uint256)", true, "a9059cbb"},
		{"ERC20", "symbol()", true, "95d89b41"},
		{"ERC20", "decimals()", true, "313ce567"},
		// The four SplitMain functions that create or update a split.
		{"ethereum.SplitMain", "createSplit(address[],uint32[],uint32,address)", true, "7601f782"},
		{"ethereum.SplitMain", "updateSplit(address,address[],uint32[],uint32)", true, "ecef0ace"},
		{"ethereum.SplitMain", "updateAndDistributeETH(address,address[],uint32[],uint32,address)", true,
			"a5e3909e"},
		{"ethereum.SplitMain",
			"updateAndDistributeERC20(address,address,address[],uint32[],uint32,address)", true, "77b1e4e9"},
		{"polygon.SplitMain", "createSplit(address[],uint32[],uint32,address)", true, "7601f782"},
		{"FullLiquidSplit", "TransferSingle(address,address,address,uint256,uint256)", false,
			"c3d58168c5ae7397731d063d5bbf3d657854427343f4c083240f7aacaa2d0f62"},
	}

	for _, test := range tests {
		t.Run(test.abi+"/"+test.signature, func(t *testing.T) {
			parsed, err := Embedded(test.abi)
			require.NoError(t, err)

			if test.function {
				function, ok := parsed.Function(test.signature)
				require.True(t, ok)
				assert.Equal(t, test.want, hex.EncodeToString(function.Selector))

				return
			}

			event, ok := parsed.Event(test.signature)
			require.True(t, ok)
			assert.Equal(t, test.want, hex.EncodeToString(event.Topic))

			byTopic, ok := parsed.EventByTopic(event.Topic)
			require.True(t, ok)
			assert.Same(t, event, byTopic)
		})
	}
}

func TestEmbeddedAllParse(t *testing.T) {
	names, err := embeddedNames()
	require.NoError(t, err)
	require.Len(t, names, 28)

	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			parsed, err := Embedded(name)
			require.NoError(t, err)

			again, err := Embedded(name)
			require.NoError(t, err)
			assert.Same(t, parsed, again)

			for signature, event := range parsed.events {
				assert.Equal(t, signature, event.Signature)
				assert.Len(t, event.Topic, 32)
				assert.Equal(t, Keccak256([]byte(signature)), event.Topic)
			}

			for signature, function := range parsed.functions {
				assert.Equal(t, signature, function.Signature)
				assert.Equal(t, Keccak256([]byte(signature))[:4], function.Selector)
			}
		})
	}

	for _, name := range []string{"", "SplitMain", "NoSuchContract", "../abi", "a/b"} {
		_, err := Embedded(name)
		assert.Error(t, err, name)
	}
}

// declaration writes an event the way a subgraph manifest does: with the
// indexed markers that are not part of the signature.
func declaration(event *Event) string {
	parts := make([]string, 0, len(event.Inputs))

	for _, input := range event.Inputs {
		if input.Indexed {
			parts = append(parts, "indexed "+input.Type)
		} else {
			parts = append(parts, input.Type)
		}
	}

	return event.Name + "(" + strings.Join(parts, ",") + ")"
}

type manifestEvent struct {
	source      string
	abiFile     string
	declaration string
	flags       []string
}

// readManifestEvents lists the events of the subgraph manifest template with
// the ABI file of their data source. The template is mustache over YAML, so
// it is read line by line.
func readManifestEvents(t *testing.T, path string) []manifestEvent {
	t.Helper()

	file, err := os.Open(path)
	require.NoError(t, err)

	defer func() { require.NoError(t, file.Close()) }()

	var (
		events    []manifestEvent
		flags     []string
		source    string
		sourceABI string
		lastName  string
		files     map[string]string
		pending   []manifestEvent
	)

	flush := func() {
		for _, event := range pending {
			file, ok := files[sourceABI]
			require.True(t, ok, "data source %s: abi %s has no file", source, sourceABI)

			event.abiFile = file
			events = append(events, event)
		}

		pending = nil
	}

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())

		switch {
		case strings.HasPrefix(line, "{{#"):
			flags = append(flags, strings.TrimSuffix(strings.TrimPrefix(line, "{{#"), "}}"))
		case strings.HasPrefix(line, "{{/"):
			require.NotEmpty(t, flags)
			flags = flags[:len(flags)-1]
		case line == "- kind: ethereum/contract":
			flush()

			source, sourceABI, lastName = "", "", ""
			files = make(map[string]string, 4)
		case strings.HasPrefix(line, "name: ") && source == "":
			source = strings.TrimPrefix(line, "name: ")
		case strings.HasPrefix(line, "abi: "):
			sourceABI = strings.TrimPrefix(line, "abi: ")
		case strings.HasPrefix(line, "- name: "):
			lastName = strings.TrimPrefix(line, "- name: ")
		case strings.HasPrefix(line, "file: ./abis/"):
			files[lastName] = strings.TrimSuffix(strings.TrimPrefix(line, "file: ./abis/"), ".json")
		case strings.HasPrefix(line, "- event: "):
			pending = append(pending, manifestEvent{
				source:      source,
				declaration: strings.TrimPrefix(line, "- event: "),
				flags:       append([]string(nil), flags...),
			})
		}
	}

	require.NoError(t, scanner.Err())
	flush()

	return events
}

// TestManifestEvents checks that every event the subgraph handles exists in
// the ABI of its data source, with the same indexed arguments, and has a
// topic.
func TestManifestEvents(t *testing.T) {
	events := readManifestEvents(t, "testdata/subgraph.template.yaml")
	require.Len(t, events, 70)

	sources := make(map[string]bool, 32)

	for _, declared := range events {
		sources[declared.source] = true

		// The subgraph build copies one of the two SplitMain ABIs to
		// SplitMain.json, chosen by the network's flag.
		abiFiles := []string{declared.abiFile}
		if declared.abiFile == "SplitMain" {
			abiFiles = []string{"ethereum.SplitMain", "polygon.SplitMain"}

			for _, flag := range declared.flags {
				if flag == "ethereum" || flag == "polygon" {
					abiFiles = []string{flag + ".SplitMain"}
				}
			}
		}

		for _, abiFile := range abiFiles {
			t.Run(declared.source+"/"+abiFile+"/"+declared.declaration, func(t *testing.T) {
				parsed, err := Embedded(abiFile)
				require.NoError(t, err)

				signature := strings.ReplaceAll(declared.declaration, "indexed ", "")

				event, ok := parsed.Event(signature)
				require.True(t, ok, "event %s not in %s.json", signature, abiFile)
				assert.Equal(t, declared.declaration, declaration(event))
				assert.Equal(t, Keccak256([]byte(signature)), event.Topic)
			})
		}
	}

	// 19 data sources (18 with an address and the address-less LiquidSplit,
	// which shares its name with a template) and 8 templates.
	assert.Len(t, sources, 26)
}

func TestParseDocumentShapes(t *testing.T) {
	const entries = `[
		{"type":"event","name":"E","inputs":[{"name":"a","type":"uint","indexed":true}]},
		{"type":"event","name":"Hidden","anonymous":true,"inputs":[]},
		{"type":"function","name":"f","inputs":[{"name":"x","type":"int"}],
		 "outputs":[{"name":"","type":"tuple[2][]","components":[
			{"name":"p","type":"address"},{"name":"q","type":"bytes3[]"}]}]},
		{"type":"constructor","inputs":[]},
		{"type":"error","name":"Bad","inputs":[]},
		{"type":"receive"}
	]`

	for name, document := range map[string]string{
		"array":    entries,
		"artifact": `{"contractName":"X","abi":` + entries + `,"bytecode":"0x"}`,
	} {
		t.Run(name, func(t *testing.T) {
			parsed, err := Parse([]byte(document))
			require.NoError(t, err)

			event, ok := parsed.Event("E(uint256)")
			require.True(t, ok)
			assert.Equal(t, "uint256", event.Inputs[0].Type)
			assert.True(t, event.Inputs[0].Indexed)

			_, ok = parsed.Event("Hidden()")
			assert.False(t, ok)

			function, ok := parsed.Function("f(int256)")
			require.True(t, ok)
			assert.Equal(t, "(address,bytes3[])[2][]", function.Outputs[0].Type)
			assert.Len(t, parsed.functions, 1)
			assert.Len(t, parsed.events, 1)
		})
	}

	bad := map[string]string{
		"not json":        `{`,
		"no abi member":   `{"bytecode":"0x"}`,
		"unknown type":    `[{"type":"function","name":"f","inputs":[{"type":"uint7"}]}]`,
		"bytes33":         `[{"type":"function","name":"f","inputs":[{"type":"bytes33"}]}]`,
		"bytes0":          `[{"type":"function","name":"f","inputs":[{"type":"bytes0"}]}]`,
		"leading zero":    `[{"type":"function","name":"f","inputs":[{"type":"uint08"}]}]`,
		"fixed point":     `[{"type":"function","name":"f","inputs":[{"type":"fixed128x18"}]}]`,
		"bad array":       `[{"type":"function","name":"f","inputs":[{"type":"uint8[x]"}]}]`,
		"array only":      `[{"type":"function","name":"f","inputs":[{"type":"[]"}]}]`,
		"huge array":      `[{"type":"function","name":"f","inputs":[{"type":"uint8[999999999]"}]}]`,
		"four indexed":    `[{"type":"event","name":"E","inputs":[` + strings.Repeat(`{"type":"bool","indexed":true},`, 3) + `{"type":"bool","indexed":true}]}]`,
		"bad output type": `[{"type":"function","name":"f","inputs":[],"outputs":[{"type":"float"}]}]`,
	}

	for name, document := range bad {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(document))
			assert.Error(t, err)
		})
	}
}
