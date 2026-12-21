package protocol

import (
	"context"

	"github.com/pk910/splits-explorer/chain"
)

// Dispatch routes a log to the handler of its event. It finds the emitting
// contract among the chain's fixed contracts and the followed contracts and
// picks the handler by the log's first topic. A log nobody handles is not an
// error: handled is false and nothing changes.
//
// The signature is frozen (see txn.go); the handlers stream builds the body.
func Dispatch(_ context.Context, _ Txn, _ *chain.Log) (handled bool, err error) {
	return false, nil
}

// NewDiscoverer returns the chain.Discoverer of this protocol: it tells the
// log fetcher which contracts a factory log creates.
//
// The signature is frozen (see txn.go); the handlers stream builds the body.
func NewDiscoverer(_ chain.Contracts) chain.Discoverer {
	return noDiscoverer{}
}

type noDiscoverer struct{}

func (noDiscoverer) Discover(*chain.Log) ([]chain.NewContract, error) { return nil, nil }
