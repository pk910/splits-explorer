import { useQuery } from '@tanstack/react-query'

import { SupportedChainId } from '~/constants/chains'
import { getReadPublicClient } from '~/utils/requests'

// The chain's gas price, refreshed while it is wanted: a caller that only
// shows it in a dialog passes whether the dialog is open.
export function useGasPrice(chainId?: SupportedChainId, enabled = true) {
  const { data, isLoading } = useQuery({
    queryKey: ['gasPrice', chainId],
    queryFn: async () => {
      if (!chainId) return 0n
      const publicClient = getReadPublicClient(chainId)
      const gasPrice = await publicClient.getGasPrice()
      return gasPrice
    },
    enabled,
    refetchInterval: 10 * 1000,
  })

  return {
    isLoading,
    gasPrice: data,
  }
}
