package importer

import (
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

// The dump names enum values with the camel-case strings of the Splits
// subgraph. The tables below translate them.

var accountTypes = map[string]splitspb.AccountType{
	"user":              splitspb.AccountType_ACCOUNT_TYPE_USER,
	"split":             splitspb.AccountType_ACCOUNT_TYPE_SPLIT,
	"splitV2":           splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2,
	"splitV2o1":         splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2O1,
	"splitV2o2":         splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2O2,
	"vesting":           splitspb.AccountType_ACCOUNT_TYPE_VESTING,
	"waterfall":         splitspb.AccountType_ACCOUNT_TYPE_WATERFALL,
	"liquidSplit":       splitspb.AccountType_ACCOUNT_TYPE_LIQUID_SPLIT,
	"swapper":           splitspb.AccountType_ACCOUNT_TYPE_SWAPPER,
	"passThroughWallet": splitspb.AccountType_ACCOUNT_TYPE_PASS_THROUGH_WALLET,
}

var parentKinds = map[string]splitspb.ParentKind{
	"liquidSplit": splitspb.ParentKind_PARENT_KIND_LIQUID_SPLIT,
	"recoup":      splitspb.ParentKind_PARENT_KIND_RECOUP,
	"diversifier": splitspb.ParentKind_PARENT_KIND_DIVERSIFIER,
}

var directions = map[string]splitspb.Direction{
	"push": splitspb.Direction_DIRECTION_PUSH,
	"pull": splitspb.Direction_DIRECTION_PULL,
}

// Names of the type column of the three oracle tables.
var oracleKinds = map[string]splitspb.OracleKind{
	"uniswapV3TWAP": splitspb.OracleKind_ORACLE_KIND_UNISWAP_V3_TWAP,
	"chainlink":     splitspb.OracleKind_ORACLE_KIND_CHAINLINK,
	"unknown":       splitspb.OracleKind_ORACLE_KIND_UNKNOWN,
}

// isSplit reports whether an account type is one of the split types: the
// contracts whose members carry what they earned.
func isSplit(kind splitspb.AccountType) bool {
	switch kind {
	case splitspb.AccountType_ACCOUNT_TYPE_SPLIT, splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2,
		splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2O1, splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2O2:
		return true
	default:
		return false
	}
}

// isContract reports whether an account type is a contract of the protocol
// whose log goes into the chain's feed and whose address is followed.
func isContract(kind splitspb.AccountType) bool {
	switch kind {
	case splitspb.AccountType_ACCOUNT_TYPE_UNSPECIFIED, splitspb.AccountType_ACCOUNT_TYPE_USER,
		splitspb.AccountType_ACCOUNT_TYPE_ORACLE:
		return false
	default:
		return true
	}
}
