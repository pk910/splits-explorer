export const ZERO = BigInt(0)
export const ONE = BigInt(1)
export const TWO = BigInt(2)
export const PERCENTAGE_SCALE = BigInt(1e6)

// Use two for the min balance because of the erc20 tokens. The min
// is actually One for eth, but this will handle both.
export const MIN_TOKEN_BALANCE = BigInt(2)
// Owner swaps skip balances worth less than this. Spam tokens below it would
// otherwise each cost a quote request and crowd out the real balances.
export const OWNER_SWAP_MIN_VALUE_USD = 1

// Min & max distributor fee (0-6%)
export const MIN_DISTRIBUTOR_FEE = 0
export const MAX_DISTRIBUTOR_FEE = 6

export const DISTRIBUTOR_FEE_MAX_DECIMALS = 4

export const MIN_SPLIT_OWNERSHIP = 0.0001
export const MAX_SPLIT_OWNERSHIP = 100.0
export const SPLIT_RECIPIENT_MAX_DECIMALS = 4

export const MIN_LIQUID_SPLIT_OWNERSHIP = 0.1
export const MAX_LIQUID_SPLIT_OWNERSHIP = 99.9
export const LIQUID_RECIPIENT_MAX_DECIMALS = 1

export const RPC_POLLING_RATE_MS = 20000

export const LIQUID_SPLIT_NFT_COUNT = 1000

export const GWEI_TO_ETH = 1e9

// Hardcoded gas price for distribution fee estimation.
export const DEFAULT_GAS_PRICE_GWEI = 50

export const SPONSORSHIP_THRESHOLD = 0.1

export const DEFAULT_DISTRIBUTION_THRESHOLD: number = 1

export const MAX_RELATED_ACCOUNTS = 1000

export const SplitV2AbiETH = [
  {
    inputs: [
      {
        indexed: false,
        name: 'amount',
        type: 'uint256',
      },
    ],
    name: 'ReceiveETH',
    type: 'event',
  },
] as const
