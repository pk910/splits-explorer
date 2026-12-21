package store

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Cached wraps a store with a bounded on-disk cache of the objects that
// passed through it. A Get is served from the cache when it can be, a Put
// updates it, a Delete drops the entry.
//
// The indexer is the only writer of its store, so what it wrote last is what
// the store holds; that is why serving reads from the cache is correct. After
// a crash between a Put to the store and the cache update the cache may be
// one write behind; the journal re-applies that write (architecture.md 6.1).
type Cached struct {
	backing Store
	disk    *FS
	filter  func(key string) bool

	mu       sync.Mutex
	maxBytes int64
	used     int64
	clock    uint64
	entries  map[string]*cacheEntry
}

type cacheEntry struct {
	size int64
	used uint64
}

var _ Store = (*Cached)(nil)

// NewCached returns st wrapped with a cache of at most maxBytes in dir. Only
// keys for which filter returns true are cached; a nil filter caches all.
// Entries left in dir by an earlier run are picked up.
func NewCached(
	ctx context.Context,
	st Store,
	dir string,
	maxBytes int64,
	filter func(key string) bool,
) (*Cached, error) {
	disk, err := NewFS(dir)
	if err != nil {
		return nil, err
	}

	c := &Cached{
		backing:  st,
		disk:     disk,
		filter:   filter,
		maxBytes: maxBytes,
		entries:  make(map[string]*cacheEntry, 1024),
	}

	err = disk.List(ctx, "", func(key string) error {
		data, _, getErr := disk.Get(ctx, key)
		if getErr != nil {
			return getErr
		}

		c.clock++
		c.entries[key] = &cacheEntry{size: int64(len(data)), used: c.clock}
		c.used += int64(len(data))

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("store: scan cache: %w", err)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	return c, c.evictLocked(ctx)
}

// Capabilities reports what the backing store supports.
func (c *Cached) Capabilities() Capabilities {
	return c.backing.Capabilities()
}

func (c *Cached) cacheable(key string) bool {
	return c.filter == nil || c.filter(key)
}

// A cache file is the version (uvarint length, bytes) followed by the object.
func encodeCacheFile(version string, data []byte) []byte {
	out := make([]byte, 0, binary.MaxVarintLen32+len(version)+len(data))
	out = binary.AppendUvarint(out, uint64(len(version)))
	out = append(out, version...)

	return append(out, data...)
}

func decodeCacheFile(file []byte) (string, []byte, bool) {
	size, n := binary.Uvarint(file)
	if n <= 0 || size > uint64(len(file)-n) {
		return "", nil, false
	}

	return string(file[n : n+int(size)]), file[n+int(size):], true
}

// Get returns an object from the cache, or from the backing store.
func (c *Cached) Get(ctx context.Context, key string) ([]byte, string, error) {
	if !c.cacheable(key) {
		return c.backing.Get(ctx, key)
	}

	c.mu.Lock()
	entry, hit := c.entries[key]

	if hit {
		c.clock++
		entry.used = c.clock
	}
	c.mu.Unlock()

	if hit {
		file, _, err := c.disk.Get(ctx, key)
		if err == nil {
			if version, data, ok := decodeCacheFile(file); ok {
				return data, version, nil
			}
		} else if !errors.Is(err, ErrNotFound) {
			return nil, "", err
		}

		// The file vanished or is damaged: fall through to the store.
		c.drop(ctx, key)
	}

	data, version, err := c.backing.Get(ctx, key)
	if err != nil {
		return nil, "", err
	}

	if err := c.remember(ctx, key, version, data); err != nil {
		return nil, "", err
	}

	return data, version, nil
}

// Put writes to the backing store, then to the cache.
func (c *Cached) Put(ctx context.Context, key string, data []byte, opts PutOptions) (string, error) {
	version, err := c.backing.Put(ctx, key, data, opts)
	if err != nil {
		return "", err
	}

	if !c.cacheable(key) {
		return version, nil
	}

	return version, c.remember(ctx, key, version, data)
}

// Delete removes an object from the backing store and the cache.
func (c *Cached) Delete(ctx context.Context, key string) error {
	if err := c.backing.Delete(ctx, key); err != nil {
		return err
	}

	c.drop(ctx, key)

	return nil
}

// List lists the backing store.
func (c *Cached) List(ctx context.Context, prefix string, fn func(key string) error) error {
	return c.backing.List(ctx, prefix, fn)
}

func (c *Cached) remember(ctx context.Context, key, version string, data []byte) error {
	file := encodeCacheFile(version, data)
	if int64(len(file)) > c.maxBytes {
		c.drop(ctx, key)

		return nil
	}

	if _, err := c.disk.Put(ctx, key, file, PutOptions{}); err != nil {
		return fmt.Errorf("store: write cache: %w", err)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if old, ok := c.entries[key]; ok {
		c.used -= old.size
	}

	c.clock++
	c.entries[key] = &cacheEntry{size: int64(len(file)), used: c.clock}
	c.used += int64(len(file))

	return c.evictLocked(ctx)
}

func (c *Cached) drop(ctx context.Context, key string) {
	c.mu.Lock()

	if old, ok := c.entries[key]; ok {
		c.used -= old.size
		delete(c.entries, key)
	}
	c.mu.Unlock()

	_ = c.disk.Delete(ctx, key)
}

// evictLocked removes least recently used entries until the cache is at most
// 90 % full. It scans all entries, which is fine because it runs only when
// the limit is crossed and then frees a tenth of the cache at once.
func (c *Cached) evictLocked(ctx context.Context) error {
	if c.used <= c.maxBytes {
		return nil
	}

	type aged struct {
		key  string
		used uint64
	}

	order := make([]aged, 0, len(c.entries))
	for key, entry := range c.entries {
		order = append(order, aged{key: key, used: entry.used})
	}

	sort.Slice(order, func(i, j int) bool { return order[i].used < order[j].used })

	target := c.maxBytes / 10 * 9

	for _, item := range order {
		if c.used <= target {
			break
		}

		if err := c.disk.Delete(ctx, item.key); err != nil {
			return fmt.Errorf("store: evict from cache: %w", err)
		}

		c.used -= c.entries[item.key].size
		delete(c.entries, item.key)
	}

	return nil
}

// Stats returns the number of cached objects and their total size.
func (c *Cached) Stats() (objects int, bytes int64) {
	c.mu.Lock()
	defer c.mu.Unlock()

	return len(c.entries), c.used
}

// HeadsOnly is a cache filter that accepts account heads, registry heads and
// feed heads: the objects the indexer reads before it appends to them. It
// recognises them by shape: "v1/{chain}/a/{address}", "v1/{chain}/reg/{name}"
// and "v1/{chain}/feed".
func HeadsOnly(key string) bool {
	parts := strings.Split(key, "/")

	if len(parts) == 3 {
		return parts[2] == "feed"
	}

	return len(parts) == 4 && (parts[2] == "a" || parts[2] == "reg")
}
