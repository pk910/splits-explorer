import { useQuery } from '@tanstack/react-query'

import { SupportedChainId } from '~/constants/chains'
import { getReadPublicClient } from '~/utils/requests'

export function useGasPrice(chainId?: SupportedChainId) {
  const { data, isLoading } = useQuery({
    queryKey: ['gasPrice', chainId],
    queryFn: async () => {
      if (!chainId) return 0n
      const publicClient = getReadPublicClient(chainId)
      const gasPrice = await publicClient.getGasPrice()
      return gasPrice
    },
    refetchInterval: 10 * 1000,
  })

  return {
    isLoading,
    gasPrice: data,
  }
}
