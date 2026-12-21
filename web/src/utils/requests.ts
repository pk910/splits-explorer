import { createPublicClient, PublicClient, Transport, Chain } from 'viem'

import { CHAIN_INFO, SupportedChainId } from '~/constants/chains'
import { MULTICALL_BATCH, chainTransport } from '~/utils/transport'

/**
 * Retries a function n number of times with exponential backoff before giving up
 */
export async function retryExponentialBackoff<
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  T extends (...arg0: any[]) => any,
>(
  fn: T,
  args: Parameters<T>,
  maxTry: number,
  retryCount = 1,
): Promise<ReturnType<T>> {
  const currRetry = typeof retryCount === 'number' ? retryCount : 1
  try {
    const result = await fn(...args)
    return result
  } catch (e) {
    if (currRetry >= maxTry) {
      throw e
    }

    await delay(1000 * Math.pow(2, retryCount - 1))
    return retryExponentialBackoff(fn, args, maxTry, currRetry + 1)
  }
}

/**
 * Retries a function n number of times with constant backoff before giving up
 */
export async function retryConstantBackoff<
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  T extends (...arg0: any[]) => any,
>(
  fn: T,
  args: Parameters<T>,
  maxTry: number,
  delayMs = 5000,
  retryCount = 1,
): Promise<ReturnType<T>> {
  const currRetry = typeof retryCount === 'number' ? retryCount : 1
  try {
    const result = await fn(...args)
    return result
  } catch (e) {
    if (currRetry >= maxTry) {
      throw e
    }

    await delay(delayMs)
    return retryConstantBackoff(fn, args, maxTry, delayMs, currRetry + 1)
  }
}

const delay: (timeoutMs: number) => void = async (timeoutMs) => {
  await new Promise((resolve) =>
    // Add a random 0 - 100 ms to timeout to avoid requests syncing up
    setTimeout(resolve, timeoutMs + getRandomTimeMs(100)),
  )
}

const getRandomTimeMs: (maxMs: number) => number = (maxMs) => {
  return Math.random() * maxMs
}

const PUBLIC_CLIENT_MAP: {
  [key: string]: PublicClient<Transport, Chain>
} = {}

export const getReadPublicClient: (
  chainId: SupportedChainId,
) => PublicClient<Transport, Chain> = (chainId) => {
  if (!PUBLIC_CLIENT_MAP[chainId]) {
    PUBLIC_CLIENT_MAP[chainId] = createPublicClient({
      chain: CHAIN_INFO[chainId].viemChain,
      transport: chainTransport(chainId),
      batch: { multicall: MULTICALL_BATCH },
    })
  }

  return PUBLIC_CLIENT_MAP[chainId]
}

export const isAlchemyPublicClient: (arg0: PublicClient) => boolean = (
  rpcPublicClient,
) => {
  if (rpcPublicClient.transport?.url?.includes('.alchemy.')) return true
  if (rpcPublicClient.transport?.url?.includes('.alchemyapi.')) return true

  return false
}

// Need to manually set value to 0 for safe apps to work due to issue in wagmi
// https://github.com/wagmi-dev/wagmi/issues/2887
export const getTransactionOverrides = () => {
  return {
    value: BigInt(0),
  }
}
