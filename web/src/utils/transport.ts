// The one way this app talks to an RPC endpoint. Every client (wagmi's, the
// read clients, the ones handed to the Splits SDK) gets its transport and its
// batching from here, so that a page costs tens of RPC requests and not
// thousands:
//
// - JSON-RPC calls made in the same moment go out as one HTTP request.
// - Contract reads made in the same moment are folded into one multicall
//   (MULTICALL_BATCH, set on the client).
// - Each chain has a list of keyless endpoints (~/constants/rpc). A request
//   an endpoint does not answer goes to the next one.
// - An endpoint that says "too many requests" (HTTP 429) is left alone for a
//   while instead of being asked again at once.
// - A request that fails everywhere is tried again twice, with a growing
//   pause, and then fails.

import { Transport, fallback, http } from 'viem'

import { CHAIN_INFO, SupportedChainId } from '~/constants/chains'

// Contract reads issued within WAIT_MS are sent as one multicall of at most
// this much call data. A public endpoint rejects a single call that is too
// large, so this stays well below what the strictest of them takes.
export const MULTICALL_BATCH = { batchSize: 8_192, wait: 16 } as const

const HTTP_BATCH = { batchSize: 50, wait: 16 } as const
const REQUEST_TIMEOUT_MS = 10_000
const RETRY_COUNT = 2
const RETRY_DELAY_MS = 500
const COOL_DOWN_MS = 20_000
const MAX_COOL_DOWN_MS = 60_000

// Until when an endpoint that answered 429 is not asked again.
const coolingUntil = new Map<string, number>()

const isCooling = (url: string): boolean =>
  (coolingUntil.get(url) ?? 0) > Date.now()

export const noteRateLimit = (url: string, retryAfter: string | null): void => {
  const seconds = Number(retryAfter)
  const pause =
    Number.isFinite(seconds) && seconds > 0
      ? Math.min(seconds * 1000, MAX_COOL_DOWN_MS)
      : COOL_DOWN_MS
  coolingUntil.set(url, Date.now() + pause)
}

// Whether a request should not be sent to `url` now: it is cooling down and
// another endpoint of the chain is not.
export const shouldSkip = (url: string, urls: string[]): boolean =>
  isCooling(url) && urls.some((other) => !isCooling(other))

export const chainTransport = (chainId: SupportedChainId): Transport => {
  const urls = CHAIN_INFO[chainId].rpcUrls

  return fallback(
    urls.map((url) =>
      http(url, {
        batch: HTTP_BATCH,
        timeout: REQUEST_TIMEOUT_MS,
        // No retry against the same endpoint: the next one is asked.
        retryCount: 0,
        onFetchRequest: () => {
          if (shouldSkip(url, urls)) {
            throw new Error(`${new URL(url).host} is rate limited, skipping it`)
          }
        },
        onFetchResponse: (response) => {
          if (response.status === 429) {
            noteRateLimit(url, response.headers.get('retry-after'))
          }
        },
      }),
    ),
    { rank: false, retryCount: RETRY_COUNT, retryDelay: RETRY_DELAY_MS },
  )
}
