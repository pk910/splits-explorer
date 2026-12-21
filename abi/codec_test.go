package abi

import (
	"encoding/hex"
	"math/big"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func word(hexDigits string) string {
	return strings.Repeat("0", 64-len(hexDigits)) + hexDigits
}

func right(hexDigits string) string {
	return hexDigits + strings.Repeat("0", 64-len(hexDigits))
}

func parseOne(t *testing.T, name, inputs string) *Function {
	t.Helper()

	parsed, err := Parse([]byte(`[{"type":"function","name":"` + name + `","inputs":` + inputs +
		`,"outputs":` + inputs + `}]`))
	require.NoError(t, err)
	require.Len(t, parsed.functions, 1)

	for _, function := range parsed.functions {
		return function
	}

	return nil
}

// TestSpecificationVectors uses the worked examples of the Solidity ABI
// specification ("Function Selector and Argument Encoding").
func TestSpecificationVectors(t *testing.T) {
	big1, big2, big3 := big.NewInt(1), big.NewInt(2), big.NewInt(3)

	tests := []struct {
		name      string
		function  string
		inputs    string
		signature string
		values    []any
		want      string
	}{
		{
			name:      "baz",
			function:  "baz",
			inputs:    `[{"name":"x","type":"uint32"},{"name":"y","type":"bool"}]`,
			signature: "baz(uint32,bool)",
			values:    []any{big.NewInt(69), true},
			want:      "cdcd77c0" + word("45") + word("1"),
		},
		{
			name:      "bar",
			function:  "bar",
			inputs:    `[{"name":"x","type":"bytes3[2]"}]`,
			signature: "bar(bytes3[2])",
			values:    []any{[]any{[]byte("abc"), []byte("def")}},
			want:      "fce353f6" + right("616263") + right("646566"),
		},
		{
			name:      "sam",
			function:  "sam",
			inputs:    `[{"name":"a","type":"bytes"},{"name":"b","type":"bool"},{"name":"c","type":"uint256[]"}]`,
			signature: "sam(bytes,bool,uint256[])",
			values:    []any{[]byte("dave"), true, []any{big1, big2, big3}},
			want: "a5643bf2" + word("60") + word("1") + word("a0") + word("4") + right("64617665") +
				word("3") + word("1") + word("2") + word("3"),
		},
		{
			name:     "f",
			function: "f",
			inputs: `[{"name":"a","type":"uint256"},{"name":"b","type":"uint32[]"},` +
				`{"name":"c","type":"bytes10"},{"name":"d","type":"bytes"}]`,
			signature: "f(uint256,uint32[],bytes10,bytes)",
			values: []any{
				big.NewInt(0x123), []any{big.NewInt(0x456), big.NewInt(0x789)},
				[]byte("1234567890"), []byte("Hello, world!"),
			},
			want: "8be65246" + word("123") + word("80") + right("31323334353637383930") + word("e0") +
				word("2") + word("456") + word("789") + word("d") + right("48656c6c6f2c20776f726c6421"),
		},
		{
			name:      "g",
			function:  "g",
			inputs:    `[{"name":"a","type":"uint256[][]"},{"name":"b","type":"string[]"}]`,
			signature: "g(uint256[][],string[])",
			values: []any{
				[]any{[]any{big1, big2}, []any{big3}},
				[]any{"one", "two", "three"},
			},
			want: "2289b18c" + word("40") + word("140") +
				word("2") + word("40") + word("a0") + word("2") + word("1") + word("2") + word("1") + word("3") +
				word("3") + word("60") + word("a0") + word("e0") +
				word("3") + right("6f6e65") + word("3") + right("74776f") + word("5") + right("7468726565"),
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			function := parseOne(t, test.function, test.inputs)
			require.Equal(t, test.signature, function.Signature)

			encoded, err := function.EncodeInput(test.values...)
			require.NoError(t, err)
			assert.Equal(t, test.want, hex.EncodeToString(encoded))

			withSelector, err := function.DecodeInput(encoded)
			require.NoError(t, err)
			assert.Equal(t, test.values, withSelector.values)

			withoutSelector, err := function.DecodeInput(encoded[4:])
			require.NoError(t, err)
			assert.Equal(t, test.values, withoutSelector.values)

			// Trailing bytes (a call embedded in a longer input) are ignored.
			embedded, err := function.DecodeInput(append(encoded, 0xde, 0xad, 0xbe, 0xef, 0x01))
			require.NoError(t, err)
			assert.Equal(t, test.values, embedded.values)

			output, err := function.DecodeOutput(encoded[4:])
			require.NoError(t, err)
			assert.Equal(t, test.values, output.values)
		})
	}
}

func bigFromString(t *testing.T, text string) *big.Int {
	t.Helper()

	value, ok := new(big.Int).SetString(text, 0)
	require.True(t, ok)

	return value
}

func TestRoundTrip(t *testing.T) {
	address1 := unhex(t, "2ed6c4b5da6378c7897ac67ba9e43102feb694ee")
	address2 := unhex(t, "8fb66f38cf86a3d5e8768f8f1754a24a6c661fb8")
	maxUint := bigFromString(t, "0x"+strings.Repeat("f", 64))
	minInt := new(big.Int).Neg(new(big.Int).Lsh(big.NewInt(1), 255))

	tests := []struct {
		name   string
		inputs string
		values []any
	}{
		{"no arguments", `[]`, []any{}},
		{
			"elementary",
			`[{"name":"a","type":"address"},{"name":"b","type":"bool"},{"name":"c","type":"uint8"},
			  {"name":"d","type":"uint256"},{"name":"e","type":"int8"},{"name":"f","type":"int256"},
			  {"name":"g","type":"bytes1"},{"name":"h","type":"bytes32"},{"name":"i","type":"int24"}]`,
			[]any{
				address1, false, big.NewInt(255), maxUint, big.NewInt(-128), minInt,
				[]byte{0xff}, Keccak256(nil), big.NewInt(-887272),
			},
		},
		{
			"empty dynamic values",
			`[{"name":"a","type":"bytes"},{"name":"b","type":"string"},{"name":"c","type":"uint8[]"},
			  {"name":"d","type":"bytes[]"}]`,
			[]any{[]byte{}, "", []any{}, []any{}},
		},
		{
			"long bytes and unicode",
			`[{"name":"a","type":"bytes"},{"name":"b","type":"string"}]`,
			[]any{[]byte(strings.Repeat("x", 97)), "grüße, 世界"},
		},
		{
			"fixed arrays",
			`[{"name":"a","type":"uint16[3]"},{"name":"b","type":"string[2]"},{"name":"c","type":"address[2][2]"},
			  {"name":"d","type":"bool[0]"}]`,
			[]any{
				[]any{big.NewInt(1), big.NewInt(2), big.NewInt(3)},
				[]any{"a", "bb"},
				[]any{[]any{address1, address2}, []any{address2, address1}},
				[]any{},
			},
		},
		{
			// CreateSwapper's parameter tuple: a tuple with a dynamic array of
			// static tuples.
			"swapper params",
			`[{"name":"params","type":"tuple","components":[
				{"name":"owner","type":"address"},{"name":"paused","type":"bool"},
				{"name":"beneficiary","type":"address"},{"name":"tokenToBeneficiary","type":"address"},
				{"name":"oracle","type":"address"},{"name":"defaultScaledOfferFactor","type":"uint32"},
				{"name":"pairScaledOfferFactors","type":"tuple[]","components":[
					{"name":"quotePair","type":"tuple","components":[
						{"name":"base","type":"address"},{"name":"quote","type":"address"}]},
					{"name":"scaledOfferFactor","type":"uint32"}]}]}]`,
			[]any{[]any{
				address1, true, address2, address1, address2, big.NewInt(990000),
				[]any{
					[]any{[]any{address1, address2}, big.NewInt(1)},
					[]any{[]any{address2, address1}, big.NewInt(2)},
				},
			}},
		},
		{
			// ExecCalls: an array of dynamic tuples.
			"calls",
			`[{"name":"calls","type":"tuple[]","components":[
				{"name":"to","type":"address"},{"name":"value","type":"uint256"},
				{"name":"data","type":"bytes"}]}]`,
			[]any{[]any{
				[]any{address1, big.NewInt(0), []byte{1, 2, 3, 4}},
				[]any{address2, maxUint, []byte{}},
			}},
		},
		{
			"nested dynamic",
			`[{"name":"a","type":"tuple[2][]","components":[
				{"name":"x","type":"string[]"},{"name":"y","type":"tuple","components":[
					{"name":"z","type":"bytes[2]"},{"name":"w","type":"int64"}]}]},
			  {"name":"b","type":"uint8"}]`,
			[]any{
				[]any{
					[]any{
						[]any{[]any{"p", "q"}, []any{[]any{[]byte{1}, []byte{}}, big.NewInt(-1)}},
						[]any{[]any{}, []any{[]any{[]byte{2, 3}, []byte{4}}, big.NewInt(7)}},
					},
				},
				big.NewInt(9),
			},
		},
		{
			"static tuple",
			`[{"name":"config","type":"tuple","components":[
				{"name":"incentive","type":"uint16"},{"name":"paused","type":"bool"}]},
			  {"name":"after","type":"uint8"}]`,
			[]any{[]any{big.NewInt(100), true}, big.NewInt(1)},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			function := parseOne(t, "f", test.inputs)

			encoded, err := function.EncodeInput(test.values...)
			require.NoError(t, err)
			require.Equal(t, 4, len(encoded)%32)

			decoded, err := function.DecodeInput(encoded)
			require.NoError(t, err)
			assert.Equal(t, test.values, decoded.values)
			assert.Equal(t, len(test.values), decoded.Len())

			again, err := function.EncodeInput(decoded.values...)
			require.NoError(t, err)
			assert.Equal(t, encoded, again)

			// A prefix either fails cleanly or, when only padding was cut off,
			// decodes to the same values. It never panics.
			for cut := range len(encoded) - 4 {
				partial, err := function.DecodeOutput(encoded[4 : 4+cut])
				if err == nil {
					require.Equal(t, test.values, partial.values, "prefix of %d bytes", cut)
				}
			}
		})
	}
}

func TestArgsAccessors(t *testing.T) {
	function := parseOne(t, "f", `[{"name":"who","type":"address"},{"name":"n","type":"uint32"},
		{"name":"ok","type":"bool"},{"name":"text","type":"string"},{"name":"raw","type":"bytes4"},
		{"name":"list","type":"uint8[]"}]`)

	who := unhex(t, "2ed6c4b5da6378c7897ac67ba9e43102feb694ee")

	encoded, err := function.EncodeInput(who, 7, true, "hi", []byte{1, 2, 3, 4}, []any{uint64(1), int64(2)})
	require.NoError(t, err)

	args, err := function.DecodeInput(encoded)
	require.NoError(t, err)

	address, err := args.Address("who")
	require.NoError(t, err)
	assert.Equal(t, who, address)

	number, err := args.Uint("n")
	require.NoError(t, err)
	assert.Equal(t, int64(7), number.Int64())

	flag, err := args.Bool("ok")
	require.NoError(t, err)
	assert.True(t, flag)

	text, err := args.String("text")
	require.NoError(t, err)
	assert.Equal(t, "hi", text)

	raw, err := args.Bytes("raw")
	require.NoError(t, err)
	assert.Equal(t, []byte{1, 2, 3, 4}, raw)

	list, err := args.Slice("list")
	require.NoError(t, err)
	assert.Equal(t, []any{big.NewInt(1), big.NewInt(2)}, list)

	_, err = args.Uint("who")
	require.Error(t, err)

	_, err = args.Uint("missing")
	require.Error(t, err)

	assert.Equal(t, who, args.At(0))
	assert.Nil(t, args.At(6))
}

func TestEncodeRejects(t *testing.T) {
	tests := []struct {
		name  string
		typ   string
		value any
	}{
		{"short address", "address", []byte{1, 2, 3}},
		{"address as string", "address", "0x00"},
		{"uint8 overflow", "uint8", big.NewInt(256)},
		{"negative uint", "uint256", big.NewInt(-1)},
		{"nil big", "uint256", (*big.Int)(nil)},
		{"int8 overflow", "int8", big.NewInt(128)},
		{"int8 underflow", "int8", big.NewInt(-129)},
		{"bytes4 length", "bytes4", []byte{1, 2, 3}},
		{"bool as int", "bool", 1},
		{"string as bytes", "string", []byte("x")},
		{"bytes as string", "bytes", "x"},
		{"array as typed slice", "uint8[]", []int{1}},
		{"fixed array length", "uint8[2]", []any{1}},
		{"element type", "uint8[]", []any{"x"}},
		{"float", "uint8", 1.5},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			function := parseOne(t, "f", `[{"name":"a","type":"`+test.typ+`"}]`)

			_, err := function.EncodeInput(test.value)
			assert.Error(t, err)
		})
	}

	function := parseOne(t, "f", `[{"name":"a","type":"bool"}]`)
	_, err := function.EncodeInput()
	require.Error(t, err)

	_, err = function.EncodeInput(true, true)
	require.Error(t, err)
}

func TestDecodeRejects(t *testing.T) {
	huge := strings.Repeat("f", 64)

	tests := []struct {
		name   string
		inputs string
		data   string
	}{
		{"empty for uint", `[{"type":"uint8"}]`, ""},
		{"short word", `[{"type":"uint8"}]`, strings.Repeat("0", 62)},
		{"dirty address", `[{"type":"address"}]`, word("1" + strings.Repeat("0", 40))},
		{"bool 2", `[{"type":"bool"}]`, word("2")},
		{"uint8 256", `[{"type":"uint8"}]`, word("100")},
		{"int8 128", `[{"type":"int8"}]`, word("80")},
		{"int8 -129", `[{"type":"int8"}]`, strings.Repeat("f", 61) + "f7f"},
		{"dirty bytes4", `[{"type":"bytes4"}]`, right("0102030405")},
		{"offset beyond data", `[{"type":"bytes"}]`, word("40")},
		{"offset huge", `[{"type":"bytes"}]`, huge},
		{"length beyond data", `[{"type":"bytes"}]`, word("20") + word("21") + right("00")},
		{"length huge", `[{"type":"string"}]`, word("20") + huge},
		{"array length beyond data", `[{"type":"uint256[]"}]`, word("20") + word("2") + word("1")},
		{"array length huge", `[{"type":"uint256[]"}]`, word("20") + huge},
		{"missing tuple member", `[{"type":"tuple","components":[{"type":"uint8"},{"type":"uint8"}]}]`, word("1")},
		{"fixed array short", `[{"type":"uint8[3]"}]`, word("1") + word("2")},
		// Every offset and length is 32: each level of nesting sees 32
		// elements again, 32^6 values in 3200 bytes.
		{
			"self reference",
			`[{"type":"uint256[][][][][][]"}]`,
			strings.Repeat(word("20"), 100),
		},
		{"empty tuples without end", `[{"type":"tuple[]","components":[]}]`, word("20") + word("7fffffff")},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			function := parseOne(t, "f", test.inputs)

			_, err := function.DecodeOutput(unhex(t, test.data))
			assert.Error(t, err)
		})
	}
}

func TestDecodeAccepts(t *testing.T) {
	tests := []struct {
		name   string
		inputs string
		data   string
		want   []any
	}{
		{"int8 -128", `[{"type":"int8"}]`, strings.Repeat("f", 62) + "80", []any{big.NewInt(-128)}},
		{"int8 127", `[{"type":"int8"}]`, word("7f"), []any{big.NewInt(127)}},
		{"int256 -1", `[{"type":"int256"}]`, strings.Repeat("f", 64), []any{big.NewInt(-1)}},
		{"dirty bytes padding", `[{"type":"bytes"}]`, word("20") + word("1") + right("41ff"), []any{[]byte("A")}},
		{
			"shared tail",
			`[{"type":"bytes"},{"type":"bytes"}]`,
			word("40") + word("40") + word("1") + right("41"),
			[]any{[]byte("A"), []byte("A")},
		},
		{"empty tuples", `[{"type":"tuple[]","components":[]}]`, word("20") + word("2"), []any{[]any{[]any{}, []any{}}}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			function := parseOne(t, "f", test.inputs)

			decoded, err := function.DecodeOutput(unhex(t, test.data))
			require.NoError(t, err)
			assert.Equal(t, test.want, decoded.values)
		})
	}
}

func TestDecodeEvent(t *testing.T) {
	parsed, err := Parse([]byte(`[{"type":"event","name":"Mixed","inputs":[
		{"name":"plainFirst","type":"uint32"},
		{"name":"who","type":"address","indexed":true},
		{"name":"note","type":"string","indexed":true},
		{"name":"list","type":"uint256[]"},
		{"name":"small","type":"int16","indexed":true},
		{"name":"flag","type":"bool"}]}]`))
	require.NoError(t, err)

	event, ok := parsed.Event("Mixed(uint32,address,string,uint256[],int16,bool)")
	require.True(t, ok)

	who := unhex(t, "2ed6c4b5da6378c7897ac67ba9e43102feb694ee")
	noteHash := Keccak256([]byte("hello"))
	topics := [][]byte{
		event.Topic,
		unhex(t, word(hex.EncodeToString(who))),
		noteHash,
		unhex(t, strings.Repeat("f", 60)+"fffe"),
	}
	data := unhex(t, word("7")+word("60")+word("1")+word("2")+word("5")+word("6"))

	args, err := event.Decode(topics, data)
	require.NoError(t, err)
	require.Equal(t, 6, args.Len())
	assert.Equal(t, []any{
		big.NewInt(7), who, noteHash, []any{big.NewInt(5), big.NewInt(6)}, big.NewInt(-2), true,
	}, args.values)

	hash, err := args.Bytes("note")
	require.NoError(t, err)
	assert.Equal(t, noteHash, hash)

	failures := map[string]struct {
		topics [][]byte
		data   []byte
	}{
		"no topics":       {nil, data},
		"other event":     {[][]byte{noteHash, topics[1], topics[2], topics[3]}, data},
		"missing topic":   {topics[:3], data},
		"extra topic":     {append(append([][]byte{}, topics...), noteHash), data},
		"short topic":     {[][]byte{topics[0], topics[1][:31], topics[2], topics[3]}, data},
		"dirty topic":     {[][]byte{topics[0], noteHash, topics[2], topics[3]}, data},
		"int16 too large": {[][]byte{topics[0], topics[1], topics[2], unhex(t, word("8000"))}, data},
		"short data":      {topics, data[:64]},
	}

	for name, failure := range failures {
		t.Run(name, func(t *testing.T) {
			_, err := event.Decode(failure.topics, failure.data)
			assert.Error(t, err)
		})
	}
}

func FuzzDecode(f *testing.F) {
	const inputs = `[{"name":"a","type":"tuple[]","components":[
		{"name":"to","type":"address"},{"name":"value","type":"uint256"},{"name":"data","type":"bytes"},
		{"name":"more","type":"string[2][]"}]},{"name":"b","type":"uint32[]"},{"name":"c","type":"int24"}]`

	parsed, err := Parse([]byte(`[{"type":"function","name":"f","inputs":` + inputs + `,"outputs":[]}]`))
	require.NoError(f, err)

	function, ok := parsed.Function("f((address,uint256,bytes,string[2][])[],uint32[],int24)")
	require.True(f, ok)

	seed, err := function.EncodeInput(
		[]any{[]any{make([]byte, 20), big.NewInt(1), []byte{1}, []any{[]any{"a", "b"}}}},
		[]any{big.NewInt(2)}, big.NewInt(-3),
	)
	require.NoError(f, err)

	f.Add(seed)
	f.Add(seed[4:])
	f.Add([]byte{})

	f.Fuzz(func(t *testing.T, data []byte) {
		decoded, err := function.DecodeInput(data)
		if err != nil {
			return
		}

		// Whatever decodes must encode again.
		_, err = function.EncodeInput(decoded.values...)
		require.NoError(t, err)
	})
}
