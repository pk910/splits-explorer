import { mainnet } from 'viem/chains'

import { SupportedChainId } from '~/constants/chains'
import { IAccountType, IAddress } from '~/types'

// The accounts shown on the home page as examples of what the protocol is
// used for. The original Explorer had this section; the texts are its.
export type FeaturedAccount = {
  heading: string
  name: string
  description: string
  address: IAddress
  chainId: SupportedChainId
  // What the account is, for the avatar while its data loads.
  type: IAccountType['type']
}

export const FEATURED_ACCOUNTS: FeaturedAccount[] = [
  {
    heading: 'Fund public goods',
    name: 'Protocol Guild',
    description:
      'Protocol Guild has created a new public goods funding mechanism.',
    address: '0x25941dC771bB64514Fc8abBce970307Fb9d477e9',
    chainId: mainnet.id,
    type: 'vesting',
  },
  {
    heading: 'Route platform fees',
    name: 'fxhash',
    description:
      'fxhash routes proceeds through the protocol on every NFT created on their platform.',
    address: '0xed650E40F7bd3812152D4BFA6740662F50e178DF',
    chainId: mainnet.id,
    type: 'user',
  },
  {
    heading: 'Swap protocol fees',
    name: 'AirSwap',
    description:
      'AirSwap automatically splits & swaps their protocol fees into ETH.',
    address: '0xaD30f7EEBD9Bd5150a256F47DA41d4403033CdF0',
    chainId: mainnet.id,
    type: 'split',
  },
  {
    heading: 'Split DAO revenue',
    name: 'Nouns',
    description:
      'Nouns splits NFT proceeds between their treasury and NFT producer.',
    address: '0xCF8AEFd3E895005C37BB7A901C1a8B253684A012',
    chainId: mainnet.id,
    type: 'split',
  },
  {
    heading: 'Fund a headless band',
    name: 'Songcamp',
    description: 'Songcamp brought together 78 musicians to create an album.',
    address: '0x8427e46826a520b1264B55f31fCB5DDFDc31E349',
    chainId: mainnet.id,
    type: 'liquidSplit',
  },
]
