package account

import (
	"fmt"

	"github.com/pk910/splits-explorer/indexer/spxpb"
)

// EventPolicy says which event types are stored and how (decision D14). The
// importer and the handlers follow the same policy, so that a store built
// from the dump and one built from the chain hold the same events.
type EventPolicy struct {
	// Drop lists event types that are not stored at all.
	Drop []spxpb.AccountEventType
	// EmbedOnly lists event types that are stored only inside the event they
	// derive from (as its children), not as entries of their own.
	EmbedOnly []spxpb.AccountEventType
}

// DefaultEventPolicy returns the planned policy: the two warehouse transfer
// event types, which the old server never showed, are dropped, and token
// withdrawals live inside their withdrawal event.
func DefaultEventPolicy() EventPolicy {
	return EventPolicy{
		Drop: []spxpb.AccountEventType{
			spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_WAREHOUSE_TRANSFER,
			spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_WAREHOUSE_RECEIVED_TRANSFER,
		},
		EmbedOnly: []spxpb.AccountEventType{
			spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_TOKEN_WITHDRAWAL,
		},
	}
}

func containsType(list []spxpb.AccountEventType, typ spxpb.AccountEventType) bool {
	for _, candidate := range list {
		if candidate == typ {
			return true
		}
	}

	return false
}

// Dropped reports whether events of a type are not stored.
func (p EventPolicy) Dropped(typ spxpb.AccountEventType) bool {
	return containsType(p.Drop, typ)
}

// EmbeddedOnly reports whether events of a type are stored only as children
// of their upstream event.
func (p EventPolicy) EmbeddedOnly(typ spxpb.AccountEventType) bool {
	return containsType(p.EmbedOnly, typ)
}

// EventPolicyConfig is the YAML form of account.EventPolicy: event types by
// their subgraph names.
type EventPolicyConfig struct {
	Drop      []string `yaml:"drop"`
	EmbedOnly []string `yaml:"embedOnly"`
}

// Policy converts the names into an event policy. A nil receiver gives the
// default policy.
func (c *EventPolicyConfig) Policy() (EventPolicy, error) {
	if c == nil {
		return DefaultEventPolicy(), nil
	}

	convert := func(names []string) ([]spxpb.AccountEventType, error) {
		out := make([]spxpb.AccountEventType, 0, len(names))

		for _, name := range names {
			typ := spxpb.AccountEventTypeFromName(name)
			if typ == spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_UNSPECIFIED {
				return nil, fmt.Errorf("account: unknown event type %q", name)
			}

			out = append(out, typ)
		}

		return out, nil
	}

	drop, err := convert(c.Drop)
	if err != nil {
		return EventPolicy{}, err
	}

	embedOnly, err := convert(c.EmbedOnly)
	if err != nil {
		return EventPolicy{}, err
	}

	return EventPolicy{Drop: drop, EmbedOnly: embedOnly}, nil
}
