package chain

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/gob"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync/atomic"

	"github.com/pk910/splits-explorer/indexer/rpc"
)

// cachedLogSource keeps the answers of a LogSource in a directory and
// serves a repeated question from there.
type cachedLogSource struct {
	dir    string
	source LogSource

	hits, misses atomic.Int64
}

var _ LogSource = (*cachedLogSource)(nil)

// LogCacheStats tells how often a cached log source answered from its
// directory.
type LogCacheStats interface {
	// CacheStats returns the questions answered from the directory and
	// those passed on.
	CacheStats() (hits, misses int64)
}

// NewCachedLogSource wraps a log source with a directory of its answers:
// one file per question, never changed and never removed. It is for
// indexing a chain's history more than once (a re-index to validate the handlers), where the
// second run then needs no node for logs and timestamps.
//
// Only what is final may be asked through it: an answer is kept for ever.
// The engine asks for finalized blocks only. Nothing of the endpoint is
// stored, only filters and logs.
func NewCachedLogSource(dir string, source LogSource) (LogSource, error) {
	if dir == "" || source == nil {
		return nil, errors.New("chain: log cache needs a directory and a log source")
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("chain: log cache: %w", err)
	}

	return &cachedLogSource{dir: dir, source: source}, nil
}

func (c *cachedLogSource) CacheStats() (hits, misses int64) {
	return c.hits.Load(), c.misses.Load()
}

// logFilterKey is the name of a filter's answer.
func logFilterKey(filter *rpc.LogFilter) string {
	hash := sha256.New()

	var number [8]byte

	write := func(value uint64) {
		binary.BigEndian.PutUint64(number[:], value)
		_, _ = hash.Write(number[:])
	}

	write(filter.FromBlock)
	write(filter.ToBlock)
	write(uint64(len(filter.Addresses)))

	for _, address := range filter.Addresses {
		write(uint64(len(address)))
		_, _ = hash.Write(address)
	}

	for _, position := range filter.Topics {
		write(uint64(len(position)))

		for _, topic := range position {
			write(uint64(len(topic)))
			_, _ = hash.Write(topic)
		}
	}

	return "logs-" + hex.EncodeToString(hash.Sum(nil)[:16])
}

func blocksKey(numbers []uint64) string {
	hash := sha256.New()

	var number [8]byte

	for _, value := range numbers {
		binary.BigEndian.PutUint64(number[:], value)
		_, _ = hash.Write(number[:])
	}

	return "blocks-" + hex.EncodeToString(hash.Sum(nil)[:16])
}

func (c *cachedLogSource) path(key string) string {
	// The last two characters spread the files over 256 directories.
	return filepath.Join(c.dir, key[len(key)-2:], key+".gob.gz")
}

// load reads a kept answer into out and reports whether there was one.
func (c *cachedLogSource) load(key string, out any) (bool, error) {
	data, err := os.ReadFile(c.path(key))
	if errors.Is(err, fs.ErrNotExist) {
		c.misses.Add(1)

		return false, nil
	}

	if err != nil {
		return false, fmt.Errorf("chain: log cache: %w", err)
	}

	reader, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return false, fmt.Errorf("chain: log cache: %s: %w", key, err)
	}

	if err := gob.NewDecoder(reader).Decode(out); err != nil {
		return false, fmt.Errorf("chain: log cache: %s: %w", key, err)
	}

	c.hits.Add(1)

	return true, nil
}

// keep stores an answer: written under another name and renamed, so that a
// file is whole or absent.
func (c *cachedLogSource) keep(key string, answer any) error {
	var buffer bytes.Buffer

	writer := gzip.NewWriter(&buffer)

	if err := gob.NewEncoder(writer).Encode(answer); err != nil {
		return fmt.Errorf("chain: log cache: encode %s: %w", key, err)
	}

	if err := writer.Close(); err != nil {
		return fmt.Errorf("chain: log cache: encode %s: %w", key, err)
	}

	path := c.path(key)

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("chain: log cache: %w", err)
	}

	temp := path + ".tmp"

	if err := os.WriteFile(temp, buffer.Bytes(), 0o644); err != nil {
		return fmt.Errorf("chain: log cache: %w", err)
	}

	if err := os.Rename(temp, path); err != nil {
		return fmt.Errorf("chain: log cache: %w", err)
	}

	return nil
}

func (c *cachedLogSource) Logs(ctx context.Context, filter *rpc.LogFilter) ([]rpc.Log, error) {
	key := logFilterKey(filter)

	var logs []rpc.Log

	found, err := c.load(key, &logs)
	if err != nil || found {
		return logs, err
	}

	if logs, err = c.source.Logs(ctx, filter); err != nil {
		return nil, err
	}

	return logs, c.keep(key, logs)
}

func (c *cachedLogSource) BlocksByNumber(ctx context.Context, numbers []uint64) ([]*rpc.Block, error) {
	key := blocksKey(numbers)

	var blocks []*rpc.Block

	found, err := c.load(key, &blocks)
	if err != nil || found {
		return blocks, err
	}

	if blocks, err = c.source.BlocksByNumber(ctx, numbers); err != nil {
		return nil, err
	}

	return blocks, c.keep(key, blocks)
}
