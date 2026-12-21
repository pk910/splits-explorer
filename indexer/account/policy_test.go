package account

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/spxpb"
)

func TestEventPolicyConfig(t *testing.T) {
	var none *EventPolicyConfig

	policy, err := none.Policy()
	require.NoError(t, err)
	assert.True(t, policy.Dropped(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_WAREHOUSE_TRANSFER))
	assert.True(t, policy.EmbeddedOnly(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_TOKEN_WITHDRAWAL))

	// An empty section switches both behaviours off.
	policy, err = (&EventPolicyConfig{}).Policy()
	require.NoError(t, err)
	assert.False(t, policy.Dropped(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_WAREHOUSE_TRANSFER))
	assert.False(t, policy.EmbeddedOnly(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_TOKEN_WITHDRAWAL))

	policy, err = (&EventPolicyConfig{Drop: []string{"setSplitEvent"}}).Policy()
	require.NoError(t, err)
	assert.True(t, policy.Dropped(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_SET_SPLIT))

	_, err = (&EventPolicyConfig{EmbedOnly: []string{"noSuchEvent"}}).Policy()
	require.ErrorContains(t, err, "noSuchEvent")
}
