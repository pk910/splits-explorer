import { toast } from 'sonner'
import { trim, toHex, UserRejectedRequestError, WalletClient } from 'viem'

import { L1ChainInfo, SupportedChainId } from '~/constants/chains'

// https://github.com/Uniswap/interface/blob/main/src/utils/addNetwork.ts

interface AddNetworkArguments {
  walletClient: WalletClient
  chainId: SupportedChainId
  info: L1ChainInfo
}

export async function addNetwork({
  walletClient,
  chainId,
  info,
}: AddNetworkArguments): Promise<null | void> {
  const formattedChainId = trim(toHex(chainId))
  try {
    await walletClient.request({
      method: 'wallet_addEthereumChain',
      params: [
        {
          chainId: formattedChainId,
          chainName: info.label,
          rpcUrls: info.rpcUrls,
          nativeCurrency: info.nativeCurrency,
          blockExplorerUrls: [info.explorer],
        },
      ],
    })
  } catch (error) {
    toast.error(`Error adding network: ${error.message}`)
    if (error instanceof UserRejectedRequestError) {
      return
    }
    throw error
  }
}
