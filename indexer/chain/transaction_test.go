package chain

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/rpc"
)

type fakeTransactionSource struct{ transaction *rpc.Transaction }

func (f *fakeTransactionSource) TransactionByHash(context.Context, []byte) (*rpc.Transaction, error) {
	if f.transaction == nil {
		return nil, rpc.ErrNotFound
	}

	return f.transaction, nil
}

func TestTransactionReader(t *testing.T) {
	source := &fakeTransactionSource{transaction: &rpc.Transaction{
		From: []byte{1}, To: []byte{2}, Input: []byte{3, 4}, Mined: true,
	}}

	transaction, err := NewTransactionReader(source).Transaction(context.Background(), []byte{0xaa})
	require.NoError(t, err)
	assert.Equal(t, &Transaction{From: []byte{1}, To: []byte{2}, Input: []byte{3, 4}}, transaction)

	// A contract creation has no target.
	source.transaction.To = nil

	transaction, err = NewTransactionReader(source).Transaction(context.Background(), []byte{0xaa})
	require.NoError(t, err)
	assert.Nil(t, transaction.To)

	// The indexer reads transactions of finalized blocks only: one the
	// node does not know or has not mined is an error.
	source.transaction.Mined = false

	_, err = NewTransactionReader(source).Transaction(context.Background(), []byte{0xaa})
	require.ErrorIs(t, err, ErrTransactionNotMined)

	_, err = NewTransactionReader(&fakeTransactionSource{}).Transaction(context.Background(), []byte{0xaa})
	require.ErrorIs(t, err, rpc.ErrNotFound)
}
