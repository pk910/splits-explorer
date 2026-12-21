package spxpb

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// Every enum value except "unspecified" must have a subgraph name, and the
// name must map back to the value.
func TestEnumNamesCoverEveryValue(t *testing.T) {
	for value := range AccountType_name {
		if value == 0 {
			continue
		}

		name := AccountType(value).SubgraphName()
		assert.NotEmpty(t, name, "AccountType %d", value)
		assert.Equal(t, AccountType(value), AccountTypeFromName(name))
	}

	for value := range ParentEntityType_name {
		if value == 0 {
			continue
		}

		name := ParentEntityType(value).SubgraphName()
		assert.NotEmpty(t, name, "ParentEntityType %d", value)
		assert.Equal(t, ParentEntityType(value), ParentEntityTypeFromName(name))
	}

	for value := range DistributeDirection_name {
		if value == 0 {
			continue
		}

		name := DistributeDirection(value).SubgraphName()
		assert.NotEmpty(t, name, "DistributeDirection %d", value)
		assert.Equal(t, DistributeDirection(value), DistributeDirectionFromName(name))
	}

	for value := range OracleType_name {
		if value == 0 {
			continue
		}

		name := OracleType(value).SubgraphName()
		assert.NotEmpty(t, name, "OracleType %d", value)
		assert.Equal(t, OracleType(value), OracleTypeFromName(name))
	}

	for value := range AccountEventType_name {
		if value == 0 {
			continue
		}

		name := AccountEventType(value).SubgraphName()
		assert.NotEmpty(t, name, "AccountEventType %d", value)
		assert.Equal(t, AccountEventType(value), AccountEventTypeFromName(name))
	}

	assert.Len(t, accountEventTypeNames, len(AccountEventType_name))
	assert.Equal(t, AccountType(0), AccountTypeFromName("nope"))
	assert.Empty(t, AccountType(99).SubgraphName())
	assert.Equal(t, "ownershipTransferredEvent",
		AccountEventType_ACCOUNT_EVENT_TYPE_OWNERSHIP_TRANSFERRED.SubgraphName())
}
