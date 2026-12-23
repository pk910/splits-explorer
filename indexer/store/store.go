// Package store is the object store the indexer writes to and everything else
// reads from: a flat key space of objects that are read and written whole.
//
// Two backends exist: a directory tree (development, tests) and an
// S3-compatible bucket. Cached wraps either one with a local on-disk cache.
package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/sirupsen/logrus"
)

// Errors returned by stores.
var (
	// ErrNotFound is returned by Get for a key that does not exist.
	ErrNotFound = errors.New("store: object not found")
	// ErrVersionMismatch is returned by a conditional Put whose expected
	// version is not the stored one.
	ErrVersionMismatch = errors.New("store: object version mismatch")
)

// Cache-Control values the indexer sets on what browsers read. The caching
// proxy in front of the bucket caches by them.
const (
	// CacheSealed is for files that are never written again: chunks that
	// are full and the details of events.
	CacheSealed = "public, max-age=31536000, immutable"
	// CacheFile is for files that are rewritten: heads, the numbered files
	// of an address that are not full, feeds.
	CacheFile = "public, max-age=30"
	// CacheList is for lists that change slowly and are read whole: the
	// tokens of a chain.
	CacheList = "public, max-age=300"
	// CacheStatus is for the status of all chains.
	CacheStatus = "public, max-age=10"
)

// PutOptions modify a Put.
type PutOptions struct {
	// CacheControl is stored with the object where the backend can do that.
	CacheControl string
	// Public makes the object readable without credentials. The s3 backend
	// sends the canned ACL "public-read" for it; OVHcloud Object Storage has
	// no bucket policies, so public access is granted per object.
	// Everything browsers read is public: heads, the numbered files of an
	// address, details, feeds and the status. The indexer's own state
	// (cursor, catalog, journals) is not.
	Public bool
	// IfVersion makes the write conditional: it succeeds only if the stored
	// object has this version. Backends without conditional writes ignore it;
	// see Capabilities.
	IfVersion string
}

// Capabilities tells what a backend can do beyond the Store interface.
type Capabilities struct {
	// ConditionalPut is true if PutOptions.IfVersion is enforced.
	ConditionalPut bool
	// CacheControl is true if PutOptions.CacheControl is stored and served.
	CacheControl bool
	// PublicACL is true if PutOptions.Public changes who can read the object.
	PublicACL bool
}

// Store is a flat object store.
type Store interface {
	// Get returns an object and its version, or ErrNotFound.
	Get(ctx context.Context, key string) (data []byte, version string, err error)
	// Put writes an object and returns its new version.
	Put(ctx context.Context, key string, data []byte, opts PutOptions) (version string, err error)
	// Delete removes an object. Deleting a missing object is not an error.
	Delete(ctx context.Context, key string) error
	// List calls fn for every key that starts with prefix, in ascending
	// order of the keys' bytes.
	List(ctx context.Context, prefix string, fn func(key string) error) error
	// Capabilities reports what the backend supports.
	Capabilities() Capabilities
}

// Open returns the store a configuration describes.
func Open(ctx context.Context, log logrus.FieldLogger, cfg *Config) (Store, error) {
	switch cfg.Type {
	case TypeFS:
		return NewFS(cfg.Path)
	case TypeS3:
		s3cfg, err := cfg.S3()
		if err != nil {
			return nil, err
		}

		return NewS3(ctx, log, s3cfg)
	default:
		return nil, fmt.Errorf("store: unknown type %q (want %q or %q)", cfg.Type, TypeFS, TypeS3)
	}
}
