package store

import (
	"context"
	"errors"
	"fmt"
	"hash/crc32"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
)

// fsSuffix is appended to a key to get its file name. The key scheme has keys
// that are prefixes of other keys ("a/{address}" and "a/{address}/e/000000"),
// which a directory tree cannot hold as a file and a directory of the same
// name. With the suffix the head becomes "a/{address}.obj" next to the
// directory "a/{address}/".
const fsSuffix = ".obj"

const fsTempPrefix = ".tmp-"

// FS is a store in a directory tree. Writes go to a temporary file in the
// target directory and are renamed into place, so readers never see a partial
// object. It does not store Cache-Control.
type FS struct {
	root    string
	counter atomic.Uint64
}

var _ Store = (*FS)(nil)

// NewFS returns a store rooted at dir, creating the directory if needed.
func NewFS(dir string) (*FS, error) {
	if dir == "" {
		return nil, errors.New("store: fs store needs a path")
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("store: create root: %w", err)
	}

	return &FS{root: dir}, nil
}

// Capabilities reports what the backend supports.
func (s *FS) Capabilities() Capabilities {
	// The version check is a read followed by a write and so only guards
	// against mistakes of a single process, which is all the indexer needs
	// from a development store.
	return Capabilities{ConditionalPut: true}
}

func (s *FS) path(key string) (string, error) {
	if key == "" || strings.HasPrefix(key, "/") || strings.HasSuffix(key, "/") {
		return "", fmt.Errorf("store: invalid key %q", key)
	}

	for _, part := range strings.Split(key, "/") {
		if part == "" || part == "." || part == ".." || strings.HasPrefix(part, fsTempPrefix) {
			return "", fmt.Errorf("store: invalid key %q", key)
		}
	}

	return filepath.Join(s.root, filepath.FromSlash(key)+fsSuffix), nil
}

func fsVersion(data []byte) string {
	return fmt.Sprintf("%08x-%x", crc32.ChecksumIEEE(data), len(data))
}

// Get returns an object and its version, or ErrNotFound.
func (s *FS) Get(ctx context.Context, key string) ([]byte, string, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}

	path, err := s.path(key)
	if err != nil {
		return nil, "", err
	}

	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, "", fmt.Errorf("%w: %s", ErrNotFound, key)
	}

	if err != nil {
		return nil, "", fmt.Errorf("store: read %s: %w", key, err)
	}

	return data, fsVersion(data), nil
}

// Put writes an object and returns its new version.
func (s *FS) Put(ctx context.Context, key string, data []byte, opts PutOptions) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	path, err := s.path(key)
	if err != nil {
		return "", err
	}

	if opts.IfVersion != "" {
		current, readErr := os.ReadFile(path)
		if readErr != nil && !errors.Is(readErr, fs.ErrNotExist) {
			return "", fmt.Errorf("store: read %s: %w", key, readErr)
		}

		if readErr != nil || fsVersion(current) != opts.IfVersion {
			return "", fmt.Errorf("%w: %s", ErrVersionMismatch, key)
		}
	}

	dir := filepath.Dir(path)
	tmp := filepath.Join(dir, fmt.Sprintf("%s%d-%d", fsTempPrefix, os.Getpid(), s.counter.Add(1)))

	err = os.WriteFile(tmp, data, 0o644)
	if errors.Is(err, fs.ErrNotExist) {
		if err = os.MkdirAll(dir, 0o755); err != nil {
			return "", fmt.Errorf("store: create directory for %s: %w", key, err)
		}

		err = os.WriteFile(tmp, data, 0o644)
	}

	if err != nil {
		return "", fmt.Errorf("store: write %s: %w", key, err)
	}

	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)

		return "", fmt.Errorf("store: write %s: %w", key, err)
	}

	return fsVersion(data), nil
}

// Delete removes an object. Deleting a missing object is not an error.
func (s *FS) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	path, err := s.path(key)
	if err != nil {
		return err
	}

	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("store: delete %s: %w", key, err)
	}

	return nil
}

// List calls fn for every key that starts with prefix, in ascending order.
func (s *FS) List(ctx context.Context, prefix string, fn func(key string) error) error {
	// Start at the deepest directory the prefix names completely.
	dir := ""
	if i := strings.LastIndexByte(prefix, '/'); i >= 0 {
		dir = prefix[:i]
	}

	return s.listDir(ctx, dir, prefix, fn)
}

// Sizes calls fn for every object with its size, in no particular order. It
// reads the directories only, not the objects, which is what makes it
// usable on a tree of hundreds of thousands of them.
func (s *FS) Sizes(ctx context.Context, fn func(key string, size int64) error) error {
	return filepath.WalkDir(s.root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("store: list %s: %w", path, err)
		}

		if err := ctx.Err(); err != nil {
			return err
		}

		name := entry.Name()
		if entry.IsDir() || strings.HasPrefix(name, fsTempPrefix) || !strings.HasSuffix(name, fsSuffix) {
			return nil
		}

		info, err := entry.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}

		if err != nil {
			return fmt.Errorf("store: list %s: %w", path, err)
		}

		relative, err := filepath.Rel(s.root, path)
		if err != nil {
			return fmt.Errorf("store: list %s: %w", path, err)
		}

		return fn(strings.TrimSuffix(filepath.ToSlash(relative), fsSuffix), info.Size())
	})
}

type fsEntry struct {
	key   string
	isDir bool
}

func (s *FS) listDir(ctx context.Context, dir, prefix string, fn func(string) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	entries, err := os.ReadDir(filepath.Join(s.root, filepath.FromSlash(dir)))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("store: list %s: %w", dir, err)
	}

	items := make([]fsEntry, 0, len(entries))

	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, fsTempPrefix) {
			continue
		}

		key := name
		if dir != "" {
			key = dir + "/" + name
		}

		if entry.IsDir() {
			items = append(items, fsEntry{key: key, isDir: true})

			continue
		}

		if trimmed, ok := strings.CutSuffix(key, fsSuffix); ok {
			items = append(items, fsEntry{key: trimmed})
		}
	}

	// Byte order of the keys: an object "x" sorts before the objects under
	// "x/", and "x/..." sorts before "xa" only if '/' < 'a', which holds for
	// every character the key scheme uses after a slash position.
	sort.Slice(items, func(i, j int) bool {
		a, b := items[i].key, items[j].key
		if items[i].isDir {
			a += "/"
		}

		if items[j].isDir {
			b += "/"
		}

		return a < b
	})

	for _, item := range items {
		if item.isDir {
			sub := item.key + "/"
			if !strings.HasPrefix(sub, prefix) && !strings.HasPrefix(prefix, sub) {
				continue
			}

			if err := s.listDir(ctx, item.key, prefix, fn); err != nil {
				return err
			}

			continue
		}

		if !strings.HasPrefix(item.key, prefix) {
			continue
		}

		if err := fn(item.key); err != nil {
			return err
		}
	}

	return nil
}
