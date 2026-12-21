// Settings read from the environment. All are optional; see the README.
//
// Next.js inlines NEXT_PUBLIC_ values into the app when it builds or starts
// the dev server, so restart after changing one.

export const GRAPHQL_URL =
  process.env.NEXT_PUBLIC_GRAPHQL_URL || 'http://localhost:8080/graphql'

// The Splits SDK reads contract metadata from the same GraphQL server for some
// transactions, such as v1 and liquid split distributions. The SDK ignores
// this config when apiKey is empty, so it needs a value. The self-hosted
// server doesn't check it.
export const SPLITS_SDK_API_CONFIG = {
  apiKey: 'local',
  serverURL: GRAPHQL_URL,
}

// Where this app runs. Used for wallet metadata.
export const SITE_URL = 'http://localhost:3000'

// Without it, chains with no NEXT_PUBLIC_RPC_URL_<chainId> use the public RPC
// that viem lists for the chain.
export const ALCHEMY_API_KEY = process.env.NEXT_PUBLIC_ALCHEMY_API_KEY || ''

// Without it, the wallet list leaves out wallets that connect through
// WalletConnect.
export const WALLETCONNECT_PROJECT_ID =
  process.env.NEXT_PUBLIC_WALLETCONNECT_PROJECT_ID || ''

// Next.js only inlines NEXT_PUBLIC_ values it can see by name, so each chain
// is listed here.
export const RPC_URL_OVERRIDES: { [chainId: number]: string | undefined } = {
  1: process.env.NEXT_PUBLIC_RPC_URL_1,
  10: process.env.NEXT_PUBLIC_RPC_URL_10,
  56: process.env.NEXT_PUBLIC_RPC_URL_56,
  100: process.env.NEXT_PUBLIC_RPC_URL_100,
  137: process.env.NEXT_PUBLIC_RPC_URL_137,
  8453: process.env.NEXT_PUBLIC_RPC_URL_8453,
  42161: process.env.NEXT_PUBLIC_RPC_URL_42161,
  7777777: process.env.NEXT_PUBLIC_RPC_URL_7777777,
  84532: process.env.NEXT_PUBLIC_RPC_URL_84532,
  11155111: process.env.NEXT_PUBLIC_RPC_URL_11155111,
}
