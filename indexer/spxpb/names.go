package spxpb

// The Splits subgraph, the Postgres dump and the GraphQL schema name enum
// values with camel-case strings ("splitV2o1", "receiveDistributionEvent").
// The tables below translate between those strings and the enum values of
// records.proto. Index 0 is the unspecified value and has no name.

var accountTypeNames = []string{
	"", "user", "split", "splitV2", "splitV2o1", "splitV2o2", "vesting", "waterfall",
	"liquidSplit", "swapper", "passThroughWallet",
}

var parentEntityTypeNames = []string{"", "liquidSplit", "recoup", "diversifier"}

var distributeDirectionNames = []string{"", "push", "pull"}

var oracleTypeNames = []string{"", "uniswapV3TWAP", "chainlink", "unknown"}

var accountEventTypeNames = []string{
	"",
	"setSplitEvent",
	"recipientAddedEvent",
	"recipientRemovedEvent",
	"distributionFeeUpdatedEvent",
	"distributionPausedEvent",
	"distributionEvent",
	"receiveDistributionEvent",
	"distributeDistributionEvent",
	"withdrawalEvent",
	"tokenWithdrawalEvent",
	"controlTransferEvent",
	"fromUserControlTransferEvent",
	"toUserControlTransferEvent",
	"createVestingModuleEvent",
	"createVestingStreamEvent",
	"releaseVestingFundsEvent",
	"receiveVestedFundsEvent",
	"createWaterfallModuleEvent",
	"waterfallRecipientAddedEvent",
	"waterfallFundsEvent",
	"receiveWaterfallFundsEvent",
	"recoverNonWaterfallFundsEvent",
	"receiveNonWaterfallFundsEvent",
	"createLiquidSplitEvent",
	"nftTransferEvent",
	"nftAddedEvent",
	"nftRemovedEvent",
	"createSwapperEvent",
	"updateSwapperBeneficiaryEvent",
	"swapperBeneficiaryAddedEvent",
	"swapperBeneficiaryRemovedEvent",
	"updateSwapperTokenEvent",
	"updateSwapperOracleEvent",
	"updateDefaultScaledOfferFactorEvent",
	"updateScaledOfferFactorOverridesEvent",
	"swapFundsEvent",
	"receiveSwappedFundsEvent",
	"createPassThroughWalletEvent",
	"updatePassThroughAccountEvent",
	"passThroughFundsEvent",
	"receivePassThroughFundsEvent",
	"receiveOwnerSwappedDiversifierFundsEvent",
	"ownerSwapDiversifierFundsEvent",
	"warehouseReceivedTransferEvent",
	"warehouseSentTransferEvent",
	"warehouseTransferEvent",
	"warehouseWithdrawEvent",
	"warehouseApprovalEvent",
	"warehouseNonceInvalidationEvent",
	"warehouseOperatorSetEvent",
	"warehouseWithdrawConfigUpdateEvent",
	"walletExecCallEvent",
	"ownershipTransferredEvent",
}

func nameOf(names []string, value int32) string {
	if value <= 0 || int(value) >= len(names) {
		return ""
	}

	return names[value]
}

func indexOf(names []string, name string) int32 {
	if name == "" {
		return 0
	}

	for i := 1; i < len(names); i++ {
		if names[i] == name {
			return int32(i)
		}
	}

	return 0
}

// SubgraphName returns the subgraph's name of the account type, or "" for an
// unspecified or unknown value.
func (x AccountType) SubgraphName() string { return nameOf(accountTypeNames, int32(x)) }

// SubgraphName returns the subgraph's name of the parent entity type.
func (x ParentEntityType) SubgraphName() string { return nameOf(parentEntityTypeNames, int32(x)) }

// SubgraphName returns the subgraph's name of the distribute direction.
func (x DistributeDirection) SubgraphName() string {
	return nameOf(distributeDirectionNames, int32(x))
}

// SubgraphName returns the subgraph's name of the oracle type.
func (x OracleType) SubgraphName() string { return nameOf(oracleTypeNames, int32(x)) }

// SubgraphName returns the subgraph's name of the event type.
func (x AccountEventType) SubgraphName() string { return nameOf(accountEventTypeNames, int32(x)) }

// AccountTypeFromName maps a subgraph name to its enum value. Unknown names
// give the unspecified value.
func AccountTypeFromName(name string) AccountType {
	return AccountType(indexOf(accountTypeNames, name))
}

// ParentEntityTypeFromName maps a subgraph name to its enum value.
func ParentEntityTypeFromName(name string) ParentEntityType {
	return ParentEntityType(indexOf(parentEntityTypeNames, name))
}

// DistributeDirectionFromName maps a subgraph name to its enum value.
func DistributeDirectionFromName(name string) DistributeDirection {
	return DistributeDirection(indexOf(distributeDirectionNames, name))
}

// OracleTypeFromName maps a subgraph name to its enum value.
func OracleTypeFromName(name string) OracleType {
	return OracleType(indexOf(oracleTypeNames, name))
}

var accountEventTypeIndex = func() map[string]AccountEventType {
	index := make(map[string]AccountEventType, len(accountEventTypeNames))
	for i := 1; i < len(accountEventTypeNames); i++ {
		index[accountEventTypeNames[i]] = AccountEventType(i)
	}

	return index
}()

// AccountEventTypeFromName maps a subgraph name to its enum value.
func AccountEventTypeFromName(name string) AccountEventType {
	return accountEventTypeIndex[name]
}
