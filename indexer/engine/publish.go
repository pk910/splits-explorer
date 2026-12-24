package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/sirupsen/logrus"

	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/splitspb"
	"github.com/pk910/splits-explorer/indexer/status"
	"github.com/pk910/splits-explorer/indexer/store"
)

// How often the two objects that span chains are written at most.
const (
	// StatusInterval is the shortest time between two writes of the status.
	StatusInterval = 10 * time.Second
	// FeedInterval is the shortest time between two writes of the feed over
	// all chains.
	FeedInterval = 30 * time.Second

	// publishTimeout bounds one round of writes, the last one at a stop
	// included.
	publishTimeout = 30 * time.Second
	// statusHeartbeat is how often a status that says who writes it is
	// written although nothing in it changed.
	statusHeartbeat = time.Minute
)

// feedView is the feed of a chain as its feed file holds it, for the feed
// over all chains. It is immutable, so that the loop of the chain can go on
// appending to its own feed while this one is read.
type feedView struct {
	feed *ledger.Feed
	// tokens is the token table of the file.
	tokens map[string]*splitspb.Token
}

var _ ledger.TokenSource = (*feedView)(nil)

// newFeedView reads the feed file of a chain; nil is a chain without one.
func newFeedView(ctx context.Context, chain uint64, file []byte) (*feedView, error) {
	key := files.FeedKey(chain)

	feed, err := ledger.LoadFeed(ctx, fileReader{key: key, file: file}, chain)
	if err != nil {
		return nil, err
	}

	view := &feedView{feed: feed}
	if file == nil {
		return view, nil
	}

	var stored splitspb.Feed
	if err := files.Decode(files.KindFeed, file, &stored); err != nil {
		return nil, fmt.Errorf("engine: %s: %w", key, err)
	}

	view.tokens = make(map[string]*splitspb.Token, len(stored.GetTokens()))
	for _, token := range stored.GetTokens() {
		view.tokens[string(token.GetAddress())] = token
	}

	return view, nil
}

func (v *feedView) Token(_ context.Context, address []byte) (*splitspb.Token, error) {
	return v.tokens[string(address)], nil
}

// publisher writes the two objects that span chains: the status of all
// chains and the feed over all chains. Neither belongs to a chain's
// journal. Both are derived from what the chains' loops report after their
// commits and are written whole, so a write that is lost (a crash between a
// commit and it, a failing store) is made good by the next one; what the
// store holds is compared with what it should hold when the process starts.
//
// Chains that this process does not index keep what the stored status says
// of them, and their feeds are read once.
type publisher struct {
	log   logrus.FieldLogger
	store store.Store
	// own are the chains whose loops report here.
	own map[uint64]struct{}

	statusEvery time.Duration
	feedEvery   time.Duration

	wake chan struct{}
	stop chan struct{}
	done chan struct{}

	mu        sync.Mutex
	chains    map[uint64]status.Chain
	feeds     map[uint64]*feedView
	feedDirty bool

	// The fields below belong to the publishing goroutine.

	// loaded: the stored objects were read.
	loaded bool
	// parts, if set, returns the parts of the status that are not about a
	// chain.
	parts func() status.Parts
	// statusBody is the status the store holds, without the time it was
	// written at; feedBody the feed over all chains it holds.
	statusBody []byte
	feedBody   []byte
	// statusAt and feedAt are when each was last written, or tried.
	statusAt time.Time
	feedAt   time.Time
}

func newPublisher(log logrus.FieldLogger, st store.Store, chains []Chain, statusEvery, feedEvery time.Duration) *publisher {
	own := make(map[uint64]struct{}, len(chains))
	for _, c := range chains {
		own[c.Info.ID] = struct{}{}
	}

	return &publisher{
		log:         log,
		store:       st,
		own:         own,
		statusEvery: statusEvery,
		feedEvery:   feedEvery,
		wake:        make(chan struct{}, 1),
		stop:        make(chan struct{}),
		done:        make(chan struct{}),
		chains:      make(map[uint64]status.Chain, len(chains)),
		feeds:       make(map[uint64]*feedView, len(chains)),
	}
}

// report is called by the loop of a chain when the chain's cursor was read
// or written. feed is the chain's feed if it was read or written as well,
// otherwise nil.
func (p *publisher) report(entry status.Chain, feed *feedView) {
	p.mu.Lock()
	p.chains[entry.ID] = entry

	// The feed over all chains is that of the mainnets: a testnet with
	// traffic in every block would leave no room for anything else.
	if feed != nil && !chain.IsTestnet(entry.ID) {
		p.feeds[entry.ID] = feed
		p.feedDirty = true
	}
	p.mu.Unlock()

	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// run publishes until end is called, and once more then.
func (p *publisher) run() {
	defer close(p.done)

	timer := time.NewTimer(time.Hour)
	defer timer.Stop()

	for {
		select {
		case <-p.stop:
			p.publish(true)

			return
		case <-p.wake:
		case <-timer.C:
		}

		if wait := p.publish(false); wait > 0 {
			timer.Reset(wait)
		}
	}
}

// end makes run write what is outstanding and waits for it.
func (p *publisher) end() {
	close(p.stop)
	<-p.done
}

// publish writes the objects that are due, or all that differ from the
// store if now is set. It returns how long to wait until the next one is
// due; zero if nothing is outstanding.
func (p *publisher) publish(now bool) time.Duration {
	ctx, cancel := context.WithTimeout(context.Background(), publishTimeout)
	defer cancel()

	if !p.loaded {
		if err := p.load(ctx); err != nil {
			p.log.WithError(err).Warn("could not read the status and the feed over all chains")

			return p.statusEvery
		}

		p.loaded = true
	}

	p.mu.Lock()

	chains := make([]status.Chain, 0, len(p.chains))
	for _, entry := range p.chains {
		chains = append(chains, entry)
	}

	var feeds []*ledger.Feed

	views := make(map[uint64]*feedView, len(p.feeds))

	if p.feedDirty {
		feeds = make([]*ledger.Feed, 0, len(p.feeds))

		for id, view := range p.feeds {
			feeds = append(feeds, view.feed)
			views[id] = view
		}

		p.feedDirty = false
	}
	p.mu.Unlock()

	var wait time.Duration

	later := func(remaining time.Duration) {
		if wait == 0 || remaining < wait {
			wait = max(remaining, time.Millisecond)
		}
	}

	if len(chains) > 0 {
		if remaining, err := p.writeStatus(ctx, chains, now); err != nil {
			p.log.WithError(err).Warn("could not write the status")
			later(p.statusEvery)
		} else if remaining > 0 {
			later(remaining)
		}

		// Come back for the next sign of life whatever the chains do.
		if p.parts != nil {
			later(statusHeartbeat)
		}
	}

	if feeds != nil {
		remaining, err := p.writeFeed(ctx, feeds, views, now)
		if err != nil {
			p.log.WithError(err).Warn("could not write the feed over all chains")

			remaining = p.feedEvery
		}

		if remaining > 0 {
			// Not written: the feeds are still to be published.
			p.mu.Lock()
			p.feedDirty = true
			p.mu.Unlock()

			later(remaining)
		}
	}

	return wait
}

// load reads what the store holds of the two objects, and the entries and
// feeds of the chains this process does not index.
func (p *publisher) load(ctx context.Context) error {
	body, _, err := p.store.Get(ctx, files.StatusKey)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}

	others := make([]status.Chain, 0, 8)

	if err == nil {
		stored, err := status.Decode(body)
		if err != nil {
			return err
		}

		for _, entry := range stored.Chains {
			if _, own := p.own[entry.ID]; !own {
				others = append(others, entry)
			}
		}
	}

	feed, _, err := p.store.Get(ctx, files.GlobalFeedKey)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}

	views := make(map[uint64]*feedView, len(others))

	for _, entry := range others {
		if chain.IsTestnet(entry.ID) {
			continue
		}

		// A cache in front of the store may hold this chain's files from a
		// time this process indexed it.
		if err := reconcile(ctx, p.store, entry.ID); err != nil {
			return err
		}

		file, _, err := NewReader(p.store).Read(ctx, files.FeedKey(entry.ID))
		if err != nil {
			return err
		}

		if views[entry.ID], err = newFeedView(ctx, entry.ID, file); err != nil {
			return err
		}
	}

	p.statusBody, p.feedBody = body, feed

	p.mu.Lock()
	defer p.mu.Unlock()

	for _, entry := range others {
		p.chains[entry.ID] = entry

		if view, ok := views[entry.ID]; ok {
			p.feeds[entry.ID] = view
		}
	}

	p.feedDirty = true

	return nil
}

// writeStatus writes the status if it differs from the stored one and its
// interval has passed. remaining is how long it has to wait otherwise.
func (p *publisher) writeStatus(ctx context.Context, chains []status.Chain, now bool) (remaining time.Duration, err error) {
	var parts status.Parts
	if p.parts != nil {
		parts = p.parts()
	}

	// What the status says apart from when it was written decides whether
	// it differs. A status that says who writes it is also written when
	// nothing differs, as the sign that the indexer runs.
	var written *uint64

	if parts.Indexer != nil {
		indexer := *parts.Indexer
		parts.Indexer, written = &indexer, &indexer.Time
		*written = 0
	}

	stable, err := status.EncodeWith(chains, parts)
	if err != nil {
		return 0, err
	}

	since := time.Since(p.statusAt)

	if bytes.Equal(stable, p.statusBody) && (written == nil || since < statusHeartbeat) {
		return 0, nil
	}

	if !now && since < p.statusEvery {
		return p.statusEvery - since, nil
	}

	p.statusAt = time.Now()
	body := stable

	if written != nil {
		*written = uint64(p.statusAt.Unix())

		if body, err = status.EncodeWith(chains, parts); err != nil {
			return 0, err
		}
	}

	_, err = p.store.Put(ctx, files.StatusKey, body,
		store.PutOptions{Public: true, CacheControl: store.CacheStatus})
	if err != nil {
		return 0, err
	}

	p.statusBody = stable

	return 0, nil
}

// writeFeed writes the feed over all chains if it differs from the stored
// one and its interval has passed.
func (p *publisher) writeFeed(
	ctx context.Context,
	feeds []*ledger.Feed,
	views map[uint64]*feedView,
	now bool,
) (remaining time.Duration, err error) {
	if since := time.Since(p.feedAt); !now && since < p.feedEvery {
		return p.feedEvery - since, nil
	}

	file, err := ledger.GlobalFeed(ctx, feeds, func(chain uint64) ledger.TokenSource {
		return views[chain]
	})
	if err != nil {
		return 0, err
	}

	if bytes.Equal(file.Body, p.feedBody) {
		return 0, nil
	}

	p.feedAt = time.Now()

	_, err = p.store.Put(ctx, file.Key, file.Body,
		store.PutOptions{Public: true, CacheControl: store.CacheFile})
	if err != nil {
		return 0, err
	}

	p.feedBody = file.Body

	return 0, nil
}
