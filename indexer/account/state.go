package account

import (
	"fmt"
	"math/big"
	"sort"

	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/spxpb"
)

// Field numbers of the record kinds in spxpb.StateRecord. They are the first
// byte of a state key.
const (
	recAccount           = 1
	recSplit             = 2
	recWaterfall         = 3
	recVesting           = 4
	recLiquidSplit       = 5
	recSwapper           = 6
	recPassThroughWallet = 7
	recUniV3Oracle       = 8
	recChainlinkOracle   = 9
	recUnknownOracle     = 10
	recTokenAmount       = 11
	recWithdrawConfig    = 12
	recBasicContract     = 13
	recDelete            = 14
	recRecipientAmount   = 15
)

// State is the folded state stream of an account: the last record per key.
type State struct {
	records map[string]*spxpb.StateRecord
}

// NewState returns an empty state.
func NewState() *State {
	return &State{records: make(map[string]*spxpb.StateRecord, 4)}
}

// clone returns a state with the same records. The records themselves are
// shared.
func (s *State) clone() *State {
	out := &State{records: make(map[string]*spxpb.StateRecord, len(s.records))}
	for key, rec := range s.records {
		out.records[key] = rec
	}

	return out
}

func amountKey(kind spxpb.TokenAmountKind, contract, token []byte) string {
	key := make([]byte, 0, 4+len(contract)+len(token))
	key = append(key, recTokenAmount, byte(kind), byte(len(contract)), byte(len(token)))
	key = append(key, contract...)
	key = append(key, token...)

	return string(key)
}

func recipientAmountKey(recipient, token []byte) string {
	key := make([]byte, 0, 2+len(recipient)+len(token))
	key = append(key, recRecipientAmount, byte(len(recipient)))
	key = append(key, recipient...)
	key = append(key, token...)

	return string(key)
}

// keyOf returns the fold key of a record. Delete records have no key of their
// own; ok is false for them and for records of an unknown kind.
func keyOf(rec *spxpb.StateRecord) (key string, ok bool) {
	switch r := rec.GetRecord().(type) {
	case *spxpb.StateRecord_Account:
		return string([]byte{recAccount}), true
	case *spxpb.StateRecord_Split:
		return string([]byte{recSplit}), true
	case *spxpb.StateRecord_Waterfall:
		return string([]byte{recWaterfall}), true
	case *spxpb.StateRecord_Vesting:
		return string([]byte{recVesting}), true
	case *spxpb.StateRecord_LiquidSplit:
		return string([]byte{recLiquidSplit}), true
	case *spxpb.StateRecord_Swapper:
		return string([]byte{recSwapper}), true
	case *spxpb.StateRecord_PassThroughWallet:
		return string([]byte{recPassThroughWallet}), true
	case *spxpb.StateRecord_Univ3Oracle:
		return string([]byte{recUniV3Oracle}), true
	case *spxpb.StateRecord_ChainlinkOracle:
		return string([]byte{recChainlinkOracle}), true
	case *spxpb.StateRecord_UnknownOracle:
		return string([]byte{recUnknownOracle}), true
	case *spxpb.StateRecord_WithdrawConfig:
		return string([]byte{recWithdrawConfig}), true
	case *spxpb.StateRecord_BasicContract:
		return string([]byte{recBasicContract}), true
	case *spxpb.StateRecord_RecipientAmount:
		return recipientAmountKey(r.RecipientAmount.GetRecipient(), r.RecipientAmount.GetToken()), true
	case *spxpb.StateRecord_TokenAmount:
		amount := r.TokenAmount

		return amountKey(amount.GetKind(), amount.GetContract(), amount.GetToken()), true
	default:
		return "", false
	}
}

func stateKeyString(key *spxpb.StateKey) string {
	if key.GetRecord() == recRecipientAmount {
		return recipientAmountKey(key.GetRecipient(), key.GetToken())
	}

	if key.GetRecord() == recTokenAmount {
		return amountKey(key.GetKind(), key.GetContract(), key.GetToken())
	}

	return string([]byte{byte(key.GetRecord())})
}

// Apply folds one record into the state. Records of a kind this version does
// not know are ignored, as a reader of an older version must.
func (s *State) Apply(rec *spxpb.StateRecord) {
	if del := rec.GetDelete(); del != nil {
		delete(s.records, stateKeyString(del.GetKey()))

		return
	}

	if key, ok := keyOf(rec); ok {
		s.records[key] = rec
	}
}

// Len returns the number of records in the folded state.
func (s *State) Len() int {
	return len(s.records)
}

// Records returns the folded records in a fixed order: by kind, token amounts
// by (kind, contract, token).
func (s *State) Records() []*spxpb.StateRecord {
	keys := make([]string, 0, len(s.records))
	for key := range s.records {
		keys = append(keys, key)
	}

	sort.Strings(keys)

	out := make([]*spxpb.StateRecord, 0, len(keys))
	for _, key := range keys {
		out = append(out, s.records[key])
	}

	return out
}

func (s *State) get(kind byte) *spxpb.StateRecord {
	return s.records[string([]byte{kind})]
}

// Account returns the account record, or nil.
func (s *State) Account() *spxpb.Account { return s.get(recAccount).GetAccount() }

// Split returns the split record, or nil.
func (s *State) Split() *spxpb.Split { return s.get(recSplit).GetSplit() }

// Waterfall returns the waterfall record, or nil.
func (s *State) Waterfall() *spxpb.Waterfall { return s.get(recWaterfall).GetWaterfall() }

// Vesting returns the vesting record, or nil.
func (s *State) Vesting() *spxpb.Vesting { return s.get(recVesting).GetVesting() }

// LiquidSplit returns the liquid split record, or nil.
func (s *State) LiquidSplit() *spxpb.LiquidSplit { return s.get(recLiquidSplit).GetLiquidSplit() }

// Swapper returns the swapper record, or nil.
func (s *State) Swapper() *spxpb.Swapper { return s.get(recSwapper).GetSwapper() }

// PassThroughWallet returns the pass-through wallet record, or nil.
func (s *State) PassThroughWallet() *spxpb.PassThroughWallet {
	return s.get(recPassThroughWallet).GetPassThroughWallet()
}

// UniV3Oracle returns the Uniswap V3 TWAP oracle record, or nil.
func (s *State) UniV3Oracle() *spxpb.UniV3Oracle { return s.get(recUniV3Oracle).GetUniv3Oracle() }

// ChainlinkOracle returns the Chainlink oracle record, or nil.
func (s *State) ChainlinkOracle() *spxpb.ChainlinkOracle {
	return s.get(recChainlinkOracle).GetChainlinkOracle()
}

// UnknownOracle returns the unknown oracle record, or nil.
func (s *State) UnknownOracle() *spxpb.UnknownOracle {
	return s.get(recUnknownOracle).GetUnknownOracle()
}

// WithdrawConfig returns the warehouse withdraw config, or nil.
func (s *State) WithdrawConfig() *spxpb.WithdrawConfig {
	return s.get(recWithdrawConfig).GetWithdrawConfig()
}

// BasicContract returns the basic contract record, or nil.
func (s *State) BasicContract() *spxpb.BasicContract {
	return s.get(recBasicContract).GetBasicContract()
}

// Contracts returns the contract records of the account as they are stored:
// split, waterfall, vesting, liquid split, swapper and pass-through wallet.
func (s *State) Contracts() []*spxpb.StateRecord {
	out := make([]*spxpb.StateRecord, 0, 1)

	for _, kind := range []byte{
		recSplit, recWaterfall, recVesting, recLiquidSplit, recSwapper, recPassThroughWallet,
	} {
		if rec := s.get(kind); rec != nil {
			out = append(out, rec)
		}
	}

	return out
}

// Oracle returns the oracle record of the address as it is stored, or nil.
// An address that holds a real oracle and an unknown one is a real oracle:
// the unknown record only says that a swapper named the address before a
// factory created the oracle.
func (s *State) Oracle() *spxpb.StateRecord {
	for _, kind := range []byte{recUniV3Oracle, recChainlinkOracle, recUnknownOracle} {
		if rec := s.get(kind); rec != nil {
			return rec
		}
	}

	return nil
}

// Type returns the account type, or the unspecified value if the account has
// no account record.
func (s *State) Type() spxpb.AccountType { return s.Account().GetType() }

// SignedAmount returns the value of a token amount record, with its sign.
func SignedAmount(amount *spxpb.TokenAmount) *big.Int {
	value := new(big.Int).SetBytes(amount.GetAmount())
	if amount.GetNegative() {
		value.Neg(value)
	}

	return value
}

// Amount returns one token amount and whether a record for it exists. The
// value can be negative.
func (s *State) Amount(kind spxpb.TokenAmountKind, contract, token []byte) (*big.Int, bool) {
	rec, ok := s.records[amountKey(kind, contract, token)]
	if !ok {
		return new(big.Int), false
	}

	return SignedAmount(rec.GetTokenAmount()), true
}

// TokenAmount returns the record of one token amount, or nil.
func (s *State) TokenAmount(kind spxpb.TokenAmountKind, contract, token []byte) *spxpb.TokenAmount {
	return s.records[amountKey(kind, contract, token)].GetTokenAmount()
}

// RecipientAmount returns what one address earned from and withdrew from
// this contract account in one token, or nil.
func (s *State) RecipientAmount(recipient, token []byte) *spxpb.RecipientAmount {
	return s.records[recipientAmountKey(recipient, token)].GetRecipientAmount()
}

// RecipientAmountKey returns the state key of one recipient amount record,
// for File.Delete.
func RecipientAmountKey(recipient, token []byte) *spxpb.StateKey {
	return &spxpb.StateKey{Record: recRecipientAmount, Recipient: recipient, Token: token}
}

// RecipientAmounts returns all recipient amount records, by recipient and
// token.
func (s *State) RecipientAmounts() []*spxpb.RecipientAmount {
	out := make([]*spxpb.RecipientAmount, 0, 8)

	for _, rec := range s.Records() {
		if amount := rec.GetRecipientAmount(); amount != nil {
			out = append(out, amount)
		}
	}

	return out
}

// Amounts returns all token amount records in key order.
func (s *State) Amounts() []*spxpb.TokenAmount {
	out := make([]*spxpb.TokenAmount, 0, len(s.records))

	for _, rec := range s.Records() {
		if amount := rec.GetTokenAmount(); amount != nil {
			out = append(out, amount)
		}
	}

	return out
}

var marshal = proto.MarshalOptions{Deterministic: true}

func marshalAll[T proto.Message](messages []T) ([][]byte, error) {
	out := make([][]byte, 0, len(messages))

	for _, message := range messages {
		encoded, err := marshal.Marshal(message)
		if err != nil {
			return nil, fmt.Errorf("account: encode record: %w", err)
		}

		out = append(out, encoded)
	}

	return out, nil
}

// AmountBytes encodes the absolute value of an integer as an amount field:
// big-endian without leading zeros, empty for zero. The sign, where a field
// can have one, is stored next to it.
func AmountBytes(value *big.Int) []byte {
	if value == nil || value.Sign() == 0 {
		return nil
	}

	return new(big.Int).Abs(value).Bytes()
}
