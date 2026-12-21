package protocol

import (
	"fmt"
	"math/big"

	"github.com/pk910/splits-explorer/indexer/abi"
)

// The functions in this file read decoded event arguments (abi.Args) into
// the Go types the handlers work with. A value of an unexpected type is an
// error, never a panic.

func addressValue(value any, what string) ([]byte, error) {
	address, ok := value.([]byte)
	if !ok || len(address) != 20 {
		return nil, fmt.Errorf("protocol: %s is not an address (%T)", what, value)
	}

	return address, nil
}

func uintValue(value any, what string) (*big.Int, error) {
	number, ok := value.(*big.Int)
	if !ok || number == nil {
		return nil, fmt.Errorf("protocol: %s is not an integer (%T)", what, value)
	}

	return number, nil
}

func sliceValue(value any, what string) ([]any, error) {
	list, ok := value.([]any)
	if !ok {
		return nil, fmt.Errorf("protocol: %s is not a list (%T)", what, value)
	}

	return list, nil
}

func addressList(value any, what string) ([][]byte, error) {
	list, err := sliceValue(value, what)
	if err != nil {
		return nil, err
	}

	out := make([][]byte, 0, len(list))

	for _, item := range list {
		address, err := addressValue(item, what)
		if err != nil {
			return nil, err
		}

		out = append(out, address)
	}

	return out, nil
}

func uintList(value any, what string) ([]*big.Int, error) {
	list, err := sliceValue(value, what)
	if err != nil {
		return nil, err
	}

	out := make([]*big.Int, 0, len(list))

	for _, item := range list {
		number, err := uintValue(item, what)
		if err != nil {
			return nil, err
		}

		out = append(out, number)
	}

	return out, nil
}

func argAddress(args abi.Args, name string) ([]byte, error) {
	value, ok := args.Get(name)
	if !ok {
		return nil, fmt.Errorf("protocol: no argument %q", name)
	}

	return addressValue(value, name)
}

func argUint(args abi.Args, name string) (*big.Int, error) {
	value, ok := args.Get(name)
	if !ok {
		return nil, fmt.Errorf("protocol: no argument %q", name)
	}

	return uintValue(value, name)
}

func argAddressList(args abi.Args, name string) ([][]byte, error) {
	value, ok := args.Get(name)
	if !ok {
		return nil, fmt.Errorf("protocol: no argument %q", name)
	}

	return addressList(value, name)
}

func argUintList(args abi.Args, name string) ([]*big.Int, error) {
	value, ok := args.Get(name)
	if !ok {
		return nil, fmt.Errorf("protocol: no argument %q", name)
	}

	return uintList(value, name)
}

// argTuple returns a tuple argument with exactly size components.
func argTuple(args abi.Args, name string, size int) ([]any, error) {
	value, ok := args.Get(name)
	if !ok {
		return nil, fmt.Errorf("protocol: no argument %q", name)
	}

	tuple, err := sliceValue(value, name)
	if err != nil {
		return nil, err
	}

	if len(tuple) != size {
		return nil, fmt.Errorf("protocol: %s has %d components, want %d", name, len(tuple), size)
	}

	return tuple, nil
}
