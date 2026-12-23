import { createSelector, createSlice, PayloadAction } from '@reduxjs/toolkit'
import { Dictionary, isEmpty, pickBy } from 'lodash'

import {
  ADDRESS_ZERO,
  CBETH_ERC20_ADDRESS,
  RETH_ERC20_ADDRESS,
} from '~/constants/addresses'
import {
  CHAIN_INFO,
  SupportedChainId,
  FULL_CHAIN_SUPPORT_LIST,
} from '~/constants/chains'
import { IAddress } from '~/types'

import type { RootState } from '~/store/store'

type IAddPricingCallPayload = { chainId: SupportedChainId; tokens: string[] }
type IresolvePricingCallPayload = {
  chainId: SupportedChainId
  tokenPrices: {
    token: string
    price: number
    symbol?: string
    decimals?: number
  }[]
}
type ILoadMetadataPayload = {
  chainId: SupportedChainId
  address: string
  symbol: string
  decimals: number
}

export type ITokenMetadata = {
  // name: string
  address: IAddress
  symbol: string
  decimals: number
  logoUri: string
  validToken?: boolean
  price?: number
}

export type IToken = ITokenMetadata & {
  price: number
}

interface TokensState {
  pendingCalls: {
    [key in SupportedChainId]: Dictionary<boolean>
  }
  byId: {
    [key in SupportedChainId]: Dictionary<Partial<IToken>>
  }
}

// At some point we may just want to host the images ourselves. This seems to work well for
// now.
// Where the image of a token is: the site serves its own copies of the
// Trust Wallet images under /icons/. `address` with its checksum.
export const getLogoUri = (
  chainID: SupportedChainId,
  address: string,
): string => {
  if (address === ADDRESS_ZERO) {
    return CHAIN_INFO[chainID].nativeCurrency.logoUri
  }
  if (chainID === 1) {
    if (address === RETH_ERC20_ADDRESS) return '/tokens/mainnet/reth.svg'
    if (address === CBETH_ERC20_ADDRESS) return '/tokens/mainnet/cbeth.png'
  }
  return `/icons/${CHAIN_INFO[chainID].network}/assets/${address}/logo.png`
}

const initialState: TokensState = {
  // No price is asked for until something shows a token: a chain's own
  // currency included, since its price is in a file of that chain.
  pendingCalls: FULL_CHAIN_SUPPORT_LIST.reduce(
    (acc, chain) => {
      acc[chain.id] = {}
      return acc
    },
    {} as TokensState['pendingCalls'],
  ),
  byId: FULL_CHAIN_SUPPORT_LIST.reduce(
    (acc, chain) => {
      const symbol = CHAIN_INFO[chain.id].nativeCurrency.symbol
      const decimals = CHAIN_INFO[chain.id].nativeCurrency.decimals
      const logoUri = CHAIN_INFO[chain.id].nativeCurrency.logoUri

      acc[chain.id] = {
        [ADDRESS_ZERO]: {
          symbol,
          decimals,
          logoUri,
        },
      }
      return acc
    },
    {} as TokensState['byId'],
  ),
}

export const tokensSlice = createSlice({
  name: 'tokens',
  initialState,
  reducers: {
    addPricingCall: (state, action: PayloadAction<IAddPricingCallPayload>) => {
      const { chainId, tokens } = action.payload
      const addressesToSet = tokens.filter(
        (address) =>
          !(
            state.byId[chainId][address]?.price !== undefined ||
            state.pendingCalls[chainId][address]
          ),
      )

      addressesToSet.forEach((address) => {
        state.pendingCalls[chainId][address] = true
      })
    },
    resolvePricingCall: (
      state,
      action: PayloadAction<IresolvePricingCallPayload>,
    ) => {
      const { chainId, tokenPrices } = action.payload
      tokenPrices.forEach((data) => {
        state.byId[chainId][data.token] ??= {}
        state.byId[chainId][data.token].price = data.price

        state.byId[chainId][data.token].logoUri = getLogoUri(
          chainId,
          data.token,
        )
        if (data.symbol) state.byId[chainId][data.token].symbol = data.symbol
        if (data.decimals)
          state.byId[chainId][data.token].decimals = data.decimals

        delete state.pendingCalls[chainId][data.token]
      })
    },
    loadMetadata: (state, action: PayloadAction<ILoadMetadataPayload>) => {
      const { chainId, address, symbol, decimals } = action.payload

      state.byId[chainId][address] ??= {}
      state.byId[chainId][address].symbol = symbol
      state.byId[chainId][address].decimals = decimals
      state.byId[chainId][address].logoUri = getLogoUri(chainId, address)
    },
  },
})

export const tokensActions = tokensSlice.actions

export const selectPendingTokensCalls = (
  state: RootState,
): {
  [key in SupportedChainId]: Dictionary<boolean>
} => {
  return pickBy(state.tokens.pendingCalls, (tokens) => !isEmpty(tokens))
}

export const selectToken = (
  state: RootState,
  address: string | null | undefined,
  chainId?: SupportedChainId,
): Partial<IToken> | undefined => {
  if (!chainId) return

  return address ? state.tokens.byId[chainId][address] : undefined
}

export const selectTokensMultichain = (
  state: RootState,
): {
  [key in SupportedChainId]: Dictionary<Partial<IToken>>
} => {
  return state.tokens.byId
}

export const selectMultiToken = createSelector(
  selectTokensMultichain,
  (_: RootState, addresses: (IAddress | null | undefined)[]) => addresses,
  (
    _: RootState,
    addresses: (IAddress | null | undefined)[],
    chainId?: SupportedChainId,
  ) => chainId,
  (tokensById, addresses, chainId) => {
    if (!chainId) return []

    const formattedAddresses = addresses.map((address) => {
      return address ? address : undefined
    })

    return formattedAddresses.map((formattedAddress) =>
      formattedAddress ? tokensById[chainId][formattedAddress] : undefined,
    )
  },
)
