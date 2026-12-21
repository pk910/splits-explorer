import { SplitsClient } from '@0xsplits/splits-sdk-react'
// can only import @0xsplits/splits-sdk-react on client

import { SupportedChainId } from '~/constants/chains'
import { getReadPublicClient } from '~/utils/requests'

const SPLITS_CLIENT_MAP: { [key: string]: SplitsClient } = {}

export const getReadSplitsClient: (
  chainId: SupportedChainId,
) => SplitsClient = (chainId) => {
  if (!SPLITS_CLIENT_MAP[chainId]) {
    const publicClient = getReadPublicClient(chainId)
    SPLITS_CLIENT_MAP[chainId] = new SplitsClient({
      chainId,
      publicClient,
    })
  }

  return SPLITS_CLIENT_MAP[chainId]
}
