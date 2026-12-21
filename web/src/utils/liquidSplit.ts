import { CHAIN_INFO, SupportedChainId } from '~/constants/chains'
import { isTestnet } from '~/utils'
import { getReadSplitsClient } from '~/utils/splitsClient'

export const chaosLiquidSplitAbi = [
  {
    inputs: [
      { internalType: 'address[]', name: 'accounts', type: 'address[]' },
      { internalType: 'contract ERC20', name: 'token', type: 'address' },
      { internalType: 'address', name: 'distributorAddress', type: 'address' },
    ],
    name: 'distributeERC20',
    outputs: [],
    stateMutability: 'nonpayable',
    type: 'function',
  },
  {
    inputs: [
      { internalType: 'address[]', name: 'accounts', type: 'address[]' },
      { internalType: 'address', name: 'distributorAddress', type: 'address' },
    ],
    name: 'distributeETH',
    outputs: [],
    stateMutability: 'nonpayable',
    type: 'function',
  },
] as const

export const fetchEncodedSvgLogo: (
  arg0: string,
  arg1: SupportedChainId,
) => Promise<string> = async (liquidSplitId, chainId) => {
  const splitsClient = getReadSplitsClient(chainId)
  if (!splitsClient.liquidSplits) return ''
  try {
    const { image } = await splitsClient.liquidSplits.getNftImage({
      liquidSplitAddress: liquidSplitId,
    })
    return image
  } catch {
    // Probably a custom liquid split and they did not define an image for it
    return ''
  }
}

export const getOpenseaLink: (
  arg0: string,
  arg1: SupportedChainId,
) => string = (liquidSplitId, chainId) => {
  const chainName = CHAIN_INFO[chainId].openseaName
  if (!chainName) return ''

  const urlStart = isTestnet(chainId) ? 'testnets.' : ''
  return `https://${urlStart}opensea.io/assets/${chainName}/${liquidSplitId}/0`
}
