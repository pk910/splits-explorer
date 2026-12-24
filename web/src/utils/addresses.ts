import { toast } from 'sonner'
import { getAddress as viemGetAddress } from 'viem'

import {
  CHAIN_INFO,
  FULL_CHAIN_ID_SUPPORT_LIST,
  SupportedChain,
  SupportedChainId,
} from '~/constants/chains'
import { IAddress } from '~/types'
import { getReadPublicClient } from '~/utils/requests'

export const getAddress: (arg0: string) => IAddress = (address) => {
  return viemGetAddress(address)
}

export const getExplorerAddressLink: (
  arg0: string | null | undefined,
  arg1: SupportedChain | undefined,
) => string | undefined = (address, chain) => {
  if (!address || !chain) return

  return getExplorerAddressLinkChainId(address, chain.id)
}

export const getExplorerAddressLinkChainId: (
  arg0: string | null | undefined,
  arg1: SupportedChainId | undefined,
) => string | undefined = (address, chainId) => {
  if (!address || !chainId) return

  const explorerLink = CHAIN_INFO[chainId].explorer
  return `${explorerLink}address/${address}`
}

export const getExplorerTransactionLink: (
  arg0: string | null | undefined,
  arg1: SupportedChain | undefined,
) => string | undefined = (transactionId, chain) => {
  if (!transactionId || !chain) return

  return getExplorerTransactionLinkChainId(transactionId, chain.id)
}

export const getExplorerTransactionLinkChainId: (
  arg0: string | null | undefined,
  arg1: SupportedChainId | undefined,
) => string | undefined = (transactionId, chainId) => {
  if (!transactionId || !chainId) return

  const explorerLink = CHAIN_INFO[chainId].explorer
  return `${explorerLink}tx/${transactionId}`
}

// "0x" and six characters of each end of an address: 0x123456...abcdef.
// `length` is how much of the start is kept.
export const shortenAddress: (arg0: string, arg1?: number) => string = (
  address,
  length = 8,
) => {
  const start = address.slice(0, length)
  const end = address.slice(address.length - 6)
  return `${start}...${end}`
}

export const shortenENS: (arg0?: string) => string | undefined = (ens) => {
  return ens && ens.length > 25
    ? ens.substring(0, 11) + '...' + ens.substring(ens.length - 11)
    : ens
}

export const isContract = async (
  address: IAddress,
): Promise<boolean | undefined> => {
  try {
    const checksumAddress = getAddress(address)

    const multichainChecks = await Promise.all(
      FULL_CHAIN_ID_SUPPORT_LIST.map(async (chainId) => {
        const publicClient = getReadPublicClient(chainId)
        const byteCode = await publicClient.getCode({
          address: checksumAddress,
        })
        const isAddressAContract = !!byteCode
        return {
          chainId: chainId,
          isAddressAContract,
        }
      }),
    )
    return multichainChecks.some((check) => check.isAddressAContract)
  } catch {
    toast.error(`Error looking up contract code.`)
  }
}
