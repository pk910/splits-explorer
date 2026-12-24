package main

import (
	"context"
	"runtime"
	"time"

	"github.com/sirupsen/logrus"

	"github.com/pk910/splits-explorer/indexer/engine"
	"github.com/pk910/splits-explorer/indexer/hints"
	"github.com/pk910/splits-explorer/indexer/prices"
	"github.com/pk910/splits-explorer/indexer/rpc"
	"github.com/pk910/splits-explorer/indexer/store"
)

// defaultStatsInterval is how often the statistics are logged if the
// configuration does not say.
const defaultStatsInterval = time.Hour

// cacheStats is the part of the local cache the statistics read.
type cacheStats interface {
	Stats() (objects int, bytes int64)
	WriteFailures() uint64
}

// priceStats is the part of the price loop the statistics read.
type priceStats interface {
	Stats() prices.Stats
}

// hintStats is the part of the hint loop the statistics read.
type hintStats interface {
	Stats() hints.Stats
}

// statsReporter logs, at an interval, what the process did in it: a line
// per endpoint, a line per chain and a line about the process. The figures
// are those of the interval with the totals since the start beside them, so
// that nobody has to stop the process to read them, and a slow growth of
// memory shows over days.
type statsReporter struct {
	log      logrus.FieldLogger
	interval time.Duration
	started  time.Time
	// endpoints are the chains' clients, by chain name.
	endpoints map[string]rpc.StatsReader
	chains    engine.StatsReader
	// cache is the local cache, or nil.
	cache cacheStats
	// bucket is the bucket behind the store, or nil for a store in a
	// directory.
	bucket *store.S3
	// prices is the price loop, or nil.
	prices priceStats
	// hints is the loop of the reports of held tokens, or nil.
	hints hintStats

	lastEndpoints map[string][]rpc.EndpointStats
	lastChains    map[string]engine.ChainStats
	lastPrices    prices.Stats
	lastHints     hints.Stats
}

func newStatsReporter(
	log logrus.FieldLogger,
	interval time.Duration,
	endpoints map[string]rpc.StatsReader,
	chains engine.StatsReader,
	cache cacheStats,
) *statsReporter {
	return &statsReporter{
		log:           log.WithField("package", "stats"),
		interval:      interval,
		started:       time.Now(),
		endpoints:     endpoints,
		chains:        chains,
		cache:         cache,
		lastEndpoints: make(map[string][]rpc.EndpointStats, len(endpoints)),
		lastChains:    make(map[string]engine.ChainStats, len(endpoints)),
	}
}

// run logs the statistics at every interval until ctx ends.
func (s *statsReporter) run(ctx context.Context) {
	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.report()
		}
	}
}

func (s *statsReporter) report() {
	for name, reader := range s.endpoints {
		now := reader.EndpointStats()
		earlier := s.lastEndpoints[name]

		for i := range now {
			var before rpc.EndpointStats
			if i < len(earlier) {
				before = earlier[i]
			}

			fields, ok := endpointLine(now[i], before)
			if !ok {
				continue
			}

			fields["chain"] = name
			fields["interval"] = s.interval.String()

			s.log.WithFields(fields).Info("rpc endpoint statistics of the interval")
		}

		s.lastEndpoints[name] = now
	}

	for _, now := range s.chains.ChainStats() {
		fields := chainLine(now, s.lastChains[now.Name])
		fields["interval"] = s.interval.String()

		s.log.WithFields(fields).Info("chain statistics of the interval")

		s.lastChains[now.Name] = now
	}

	if s.prices != nil {
		s.reportPrices()
	}

	if s.hints != nil {
		now, before := s.hints.Stats(), s.lastHints

		s.log.WithFields(logrus.Fields{
			"interval":     s.interval.String(),
			"pulled":       now.Pulled - before.Pulled,
			"dropped":      now.Dropped - before.Dropped,
			"verified":     now.Verified - before.Verified,
			"refused":      now.Refused - before.Refused,
			"listed":       now.Listed - before.Listed,
			"reads":        now.Reads - before.Reads,
			"readFailures": now.ReadFailures - before.ReadFailures,
			"pollFailures": now.PollFailures - before.PollFailures,
			"pending":      now.Pending,
			"waiting":      now.Waiting,
			"pulledTotal":  now.Pulled,
			"listedTotal":  now.Listed,
			"refusedTotal": now.Refused,
		}).Info("statistics of the reports of held tokens")

		s.lastHints = now
	}

	var memory runtime.MemStats

	runtime.ReadMemStats(&memory)

	fields := logrus.Fields{
		"interval":      s.interval.String(),
		"uptime":        time.Since(s.started).Round(time.Second).String(),
		"heapInUse":     memory.HeapInuse,
		"heapSys":       memory.HeapSys,
		"sys":           memory.Sys,
		"goroutines":    runtime.NumGoroutine(),
		"gcCount":       memory.NumGC,
		"heapInUseMiB":  memory.HeapInuse >> 20,
		"sysMiB":        memory.Sys >> 20,
		"heapObjects":   memory.HeapObjects,
		"gcPauseTotal":  time.Duration(memory.PauseTotalNs).Round(time.Millisecond).String(),
		"stackInUseMiB": memory.StackInuse >> 20,
	}

	if s.bucket != nil {
		fields["storeRetries"], fields["storeSignatureRefusals"] = s.bucket.Retries()
	}

	if s.cache != nil {
		objects, bytes := s.cache.Stats()
		fields["cacheEntries"] = objects
		fields["cacheBytes"] = bytes
		fields["cacheWriteFailures"] = s.cache.WriteFailures()
	}

	s.log.WithFields(fields).Info("process statistics")
}

// endpointLine returns the fields of an endpoint's line: the counts since
// before under the names of the line at stop, the totals since the start
// beside them. ok is false for an endpoint that had no call since before
// and is neither parked nor put aside: it gets no line.
func endpointLine(now, before rpc.EndpointStats) (fields logrus.Fields, ok bool) {
	delta := now.Since(before)

	if delta.Calls == 0 && delta.Requests == 0 && delta.Behind == 0 && !now.Parked && !now.PutAside {
		return nil, false
	}

	fields = delta.Fields()
	fields["requestsTotal"] = now.Requests
	fields["callsTotal"] = now.Calls
	fields["logQueriesTotal"] = now.LogQueries
	fields["failedTotal"] = now.Failures
	fields["rateLimitedTotal"] = now.RateLimited
	fields["rangeRefusalsTotal"] = now.RangeRefusals
	fields["behindTotal"] = now.Behind

	return fields, true
}

// chainLine returns the fields of a chain's line: the counts since before,
// the totals since the start beside them, and where the chain stands.
func chainLine(now, before engine.ChainStats) logrus.Fields {
	delta := now.Since(before)

	return logrus.Fields{
		"chain":             now.Name,
		"chain_id":          now.ID,
		"passes":            delta.Passes,
		"passesFailed":      delta.PassesFailed,
		"batches":           delta.Batches,
		"logs":              delta.Logs,
		"files":             delta.Files,
		"blocks":            delta.Blocks,
		"oversizedFiles":    delta.Oversized,
		"passesTotal":       now.Passes,
		"passesFailedTotal": now.PassesFailed,
		"batchesTotal":      now.Batches,
		"logsTotal":         now.Logs,
		"filesTotal":        now.Files,
		"blocksTotal":       now.Blocks,
		"block":             now.Block,
		"finalized":         now.Finalized,
		"behind":            now.Behind(),
	}
}

// reportPrices logs what the price loop did in the interval, with the
// totals since the start beside it, and where the tokens of each chain
// stand.
func (s *statsReporter) reportPrices() {
	now, before := s.prices.Stats(), s.lastPrices

	s.log.WithFields(logrus.Fields{
		"interval":                 s.interval.String(),
		"defiLlama":                onOff(now.DefiLlama),
		"dexScreener":              onOff(now.DexScreener),
		"coinGecko":                onOff(now.CoinGecko),
		"defiLlamaRequests":        now.DefiLlamaRequests - before.DefiLlamaRequests,
		"defiLlamaFailed":          now.DefiLlamaFailures - before.DefiLlamaFailures,
		"dexScreenerRequests":      now.DexScreenerRequests - before.DexScreenerRequests,
		"dexScreenerFailed":        now.DexScreenerFailures - before.DexScreenerFailures,
		"dexScreenerNoPool":        now.NoPool - before.NoPool,
		"dexScreenerSmallPool":     now.SmallPool - before.SmallPool,
		"dexScreenerUnpricedQuote": now.UnpricedQuote - before.UnpricedQuote,
		"coinGeckoRequests":        now.CoinGeckoRequests - before.CoinGeckoRequests,
		"coinGeckoFailed":          now.CoinGeckoFailures - before.CoinGeckoFailures,
		"coinGeckoThinVolume":      now.ThinVolume - before.ThinVolume,
		"promoted":                 now.Promoted - before.Promoted,
		"demoted":                  now.Demoted - before.Demoted,
		"files":                    now.FilesWritten - before.FilesWritten,
		"defiLlamaRequestsTotal":   now.DefiLlamaRequests,
		"defiLlamaFailedTotal":     now.DefiLlamaFailures,
		"dexScreenerRequestsTotal": now.DexScreenerRequests,
		"dexScreenerFailedTotal":   now.DexScreenerFailures,
		"coinGeckoRequestsTotal":   now.CoinGeckoRequests,
		"coinGeckoFailedTotal":     now.CoinGeckoFailures,
		"promotedTotal":            now.Promoted,
		"demotedTotal":             now.Demoted,
	}).Info("price statistics of the interval")

	for _, line := range now.Chains {
		s.log.WithFields(logrus.Fields{
			"chain": line.Name, "priced": line.Priced(), "unpriced": line.Unpriced,
			"defiLlama": line.DefiLlama, "dexScreener": line.DexScreener, "coinGecko": line.CoinGecko,
		}).Info("prices of the chain's tokens")
	}

	s.lastPrices = now
}

func onOff(on bool) string {
	if on {
		return "on"
	}

	return "off"
}
