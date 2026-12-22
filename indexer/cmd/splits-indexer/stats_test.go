package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/engine"
	"github.com/pk910/splits-explorer/indexer/rpc"
)

func TestEndpointLineHoldsTheIntervalAndTheTotals(t *testing.T) {
	before := rpc.EndpointStats{
		Index: 2, Priority: 2, Weight: 3,
		Requests: 100, Calls: 250, LogQueries: 40, Failures: 5, RateLimited: 3, RangeRefusals: 1, Behind: 2,
	}
	now := before
	now.Requests, now.Calls, now.LogQueries = 130, 300, 52
	now.Failures, now.RateLimited, now.RangeRefusals, now.Behind = 6, 3, 1, 5
	now.LogRange, now.LogRangeKnown = 100, true

	fields, ok := endpointLine(now, before)
	require.True(t, ok)

	assert.Equal(t, int64(30), fields["requests"])
	assert.Equal(t, int64(50), fields["calls"])
	assert.Equal(t, int64(12), fields["logQueries"])
	assert.Equal(t, int64(1), fields["failed"])
	assert.Equal(t, int64(0), fields["rateLimited"])
	assert.Equal(t, int64(0), fields["rangeRefusals"])
	assert.Equal(t, int64(3), fields["behind"])

	assert.Equal(t, int64(130), fields["requestsTotal"])
	assert.Equal(t, int64(300), fields["callsTotal"])
	assert.Equal(t, int64(52), fields["logQueriesTotal"])
	assert.Equal(t, int64(6), fields["failedTotal"])
	assert.Equal(t, int64(5), fields["behindTotal"])

	// What is known about the endpoint is that of now, not a difference.
	assert.Equal(t, 2, fields["endpoint"])
	assert.Equal(t, 3, fields["weight"])
	assert.Equal(t, uint64(100), fields["logRange"])

	// The first interval counts from zero.
	fields, ok = endpointLine(before, rpc.EndpointStats{})
	require.True(t, ok)
	assert.Equal(t, int64(250), fields["calls"])
}

func TestEndpointLineOnlyForEndpointsWithSomethingToSay(t *testing.T) {
	idle := rpc.EndpointStats{Index: 1, Requests: 10, Calls: 10}

	_, ok := endpointLine(idle, idle)
	assert.False(t, ok, "no call in the interval")

	parked := idle
	parked.Parked = true

	fields, ok := endpointLine(parked, idle)
	require.True(t, ok, "a parked endpoint is shown although nothing was sent to it")
	assert.Equal(t, int64(0), fields["calls"])
	assert.Equal(t, true, fields["parked"])

	aside := idle
	aside.PutAside = true

	_, ok = endpointLine(aside, idle)
	assert.True(t, ok)
}

func TestChainLineHoldsTheIntervalAndTheTotals(t *testing.T) {
	before := engine.ChainStats{
		Name: "base", ID: 8453, Passes: 10, PassesFailed: 1, Batches: 4, Logs: 90, Files: 300, Blocks: 5000,
		Block: 1000, Finalized: 1000,
	}
	now := engine.ChainStats{
		Name: "base", ID: 8453, Passes: 22, PassesFailed: 3, Batches: 9, Logs: 150, Files: 420, Blocks: 5600,
		Block: 1600, Finalized: 1750,
	}

	fields := chainLine(now, before)

	assert.Equal(t, int64(12), fields["passes"])
	assert.Equal(t, int64(2), fields["passesFailed"])
	assert.Equal(t, int64(5), fields["batches"])
	assert.Equal(t, int64(60), fields["logs"])
	assert.Equal(t, int64(120), fields["files"])
	assert.Equal(t, int64(600), fields["blocks"])
	assert.Equal(t, int64(22), fields["passesTotal"])
	assert.Equal(t, int64(420), fields["filesTotal"])
	assert.Equal(t, uint64(1600), fields["block"])
	assert.Equal(t, uint64(150), fields["behind"])

	// A chain ahead of the finalized block it was told is not behind.
	now.Finalized = 1500
	assert.Equal(t, uint64(0), chainLine(now, before)["behind"])
}
