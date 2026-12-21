package abi

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
)

// jsonEntry is one element of an ABI document.
type jsonEntry struct {
	Type      string         `json:"type"`
	Name      string         `json:"name"`
	Anonymous bool           `json:"anonymous"`
	Inputs    []jsonArgument `json:"inputs"`
	Outputs   []jsonArgument `json:"outputs"`
}

// parse reads an ABI document: either the bare ABI array or a compiler
// artifact (Hardhat, Foundry) that holds the array under the key "abi".
//
// Constructors, errors, fallback and receive entries are skipped, and so are
// anonymous events: they have no signature topic to find them by.
func parse(document []byte) (*ABI, error) {
	var entries []jsonEntry

	trimmed := bytes.TrimSpace(document)
	if len(trimmed) > 0 && trimmed[0] == '{' {
		var artifact struct {
			ABI *[]jsonEntry `json:"abi"`
		}

		if err := json.Unmarshal(trimmed, &artifact); err != nil {
			return nil, fmt.Errorf("abi: parse artifact: %w", err)
		}

		if artifact.ABI == nil {
			return nil, errors.New("abi: artifact has no \"abi\" member")
		}

		entries = *artifact.ABI
	} else if err := json.Unmarshal(trimmed, &entries); err != nil {
		return nil, fmt.Errorf("abi: parse: %w", err)
	}

	parsed := &ABI{
		events:    make(map[string]*Event, len(entries)),
		functions: make(map[string]*Function, len(entries)),
	}

	for i := range entries {
		entry := &entries[i]

		switch entry.Type {
		case "event":
			if entry.Anonymous {
				continue
			}

			event, err := parseEvent(entry)
			if err != nil {
				return nil, err
			}

			parsed.events[event.Signature] = event
		case "function":
			function, err := parseFunction(entry)
			if err != nil {
				return nil, err
			}

			parsed.functions[function.Signature] = function
		}
	}

	return parsed, nil
}

func parseArguments(owner string, list []jsonArgument) ([]Argument, string, error) {
	arguments := make([]Argument, 0, len(list))
	canonical := make([]string, 0, len(list))

	for i := range list {
		typ, err := parseType(list[i].Type, list[i].Components)
		if err != nil {
			return nil, "", fmt.Errorf("%w (argument %d of %s)", err, i, owner)
		}

		arguments = append(arguments, Argument{
			Name:    list[i].Name,
			Type:    typ.canonical,
			Indexed: list[i].Indexed,
			typ:     typ,
		})
		canonical = append(canonical, typ.canonical)
	}

	return arguments, "(" + strings.Join(canonical, ",") + ")", nil
}

func parseEvent(entry *jsonEntry) (*Event, error) {
	inputs, list, err := parseArguments("event "+entry.Name, entry.Inputs)
	if err != nil {
		return nil, err
	}

	indexed := 0

	for i := range inputs {
		if inputs[i].Indexed {
			indexed++
		}
	}

	if indexed > 3 {
		return nil, fmt.Errorf("abi: event %s has %d indexed arguments", entry.Name, indexed)
	}

	signature := entry.Name + list

	return &Event{
		Name:      entry.Name,
		Signature: signature,
		Topic:     keccak256([]byte(signature)),
		Inputs:    inputs,
	}, nil
}

func parseFunction(entry *jsonEntry) (*Function, error) {
	inputs, list, err := parseArguments("function "+entry.Name, entry.Inputs)
	if err != nil {
		return nil, err
	}

	outputs, _, err := parseArguments("function "+entry.Name, entry.Outputs)
	if err != nil {
		return nil, err
	}

	// No function argument is indexed, whatever the document says.
	for i := range inputs {
		inputs[i].Indexed = false
	}

	for i := range outputs {
		outputs[i].Indexed = false
	}

	signature := entry.Name + list

	return &Function{
		Name:      entry.Name,
		Signature: signature,
		Selector:  keccak256([]byte(signature))[:4],
		Inputs:    inputs,
		Outputs:   outputs,
	}, nil
}

//go:embed abis/*.json
var embeddedFiles embed.FS

var (
	embeddedMu    sync.Mutex
	embeddedCache = make(map[string]*ABI, 32)
)

// embedded parses an embedded ABI file once and returns the shared result.
// An *ABI is never changed after it is built.
func embedded(name string) (*ABI, error) {
	if name == "" || strings.ContainsAny(name, "/\\") {
		return nil, fmt.Errorf("abi: no embedded ABI %q", name)
	}

	embeddedMu.Lock()
	defer embeddedMu.Unlock()

	if cached, ok := embeddedCache[name]; ok {
		return cached, nil
	}

	document, err := embeddedFiles.ReadFile("abis/" + name + ".json")
	if err != nil {
		return nil, fmt.Errorf("abi: no embedded ABI %q", name)
	}

	parsed, err := parse(document)
	if err != nil {
		return nil, fmt.Errorf("abi: embedded ABI %q: %w", name, err)
	}

	embeddedCache[name] = parsed

	return parsed, nil
}

// embeddedNames lists the embedded ABIs.
func embeddedNames() ([]string, error) {
	entries, err := embeddedFiles.ReadDir("abis")
	if err != nil {
		return nil, fmt.Errorf("abi: list embedded ABIs: %w", err)
	}

	names := make([]string, 0, len(entries))

	for _, entry := range entries {
		names = append(names, strings.TrimSuffix(entry.Name(), ".json"))
	}

	return names, nil
}
