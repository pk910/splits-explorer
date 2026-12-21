package store

import (
	"context"

	"golang.org/x/sync/errgroup"
)

// DeletePrefix deletes every object whose key starts with prefix, with up to
// workers deletes in flight, and returns how many it removed. The store's own
// rate limit applies.
func DeletePrefix(ctx context.Context, st Store, prefix string, workers int) (int, error) {
	keys := make([]string, 0, 1024)

	err := st.List(ctx, prefix, func(key string) error {
		keys = append(keys, key)

		return nil
	})
	if err != nil {
		return 0, err
	}

	group, groupCtx := errgroup.WithContext(ctx)
	group.SetLimit(max(workers, 1))

	for _, key := range keys {
		group.Go(func() error {
			return st.Delete(groupCtx, key)
		})
	}

	if err := group.Wait(); err != nil {
		return 0, err
	}

	return len(keys), nil
}
