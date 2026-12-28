// Settings read from the environment. All are optional; see the README.
//
// Next.js inlines NEXT_PUBLIC_ values into the app when it builds or starts
// the dev server, so restart after changing one.

// Where the indexed data is read from: the object store written by
// splits-indexer. The default is the same origin, where the web server passes
// /v1/ on to the bucket.
export const DATA_URL = (process.env.NEXT_PUBLIC_DATA_URL || '/v1').replace(
  /\/$/,
  '',
)

// Where the page sends what it writes: one path on its own origin, which
// the web server hands to the receiver.
export const API_URL = '/api'

// The Splits SDK only makes its data client when it is given a server to
// ask. The data client's calls are answered from the files of the data
// store (~/data/sdk), so nothing is ever sent to this address and no server
// serves it.
export const SPLITS_SDK_API_CONFIG = {
  apiKey: 'local',
  serverURL: '/__not-served',
}

// Where this app runs. Used for wallet metadata.
// The site's main address. splits-explorer.pk910.de serves the same site.
export const SITE_URL = 'https://splits-explorer.org'

// The repository of this self-hosted copy.
export const REPOSITORY_URL = 'https://github.com/pk910/splits-explorer'

// No provider key is ever built into the site: a NEXT_PUBLIC_ value is
// readable by every visitor. This stays empty; it exists because the upstream
// code reads it.
export const ALCHEMY_API_KEY = ''

// Without it, the wallet list leaves out wallets that connect through
// WalletConnect.
export const WALLETCONNECT_PROJECT_ID =
  process.env.NEXT_PUBLIC_WALLETCONNECT_PROJECT_ID || ''

// RPC endpoints by chain id. A chain without one uses the public RPC that
// viem lists for it. Next.js only inlines NEXT_PUBLIC_ values it can see by
// name, so each chain is listed here.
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
  560048: process.env.NEXT_PUBLIC_RPC_URL_560048,
  11155111: process.env.NEXT_PUBLIC_RPC_URL_11155111,
}
