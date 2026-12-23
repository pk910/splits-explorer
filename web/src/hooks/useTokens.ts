import { useEffect, useMemo } from 'react'

import { isAddress } from 'viem'

import { ADDRESS_ZERO } from '~/constants/addresses'
import { SupportedChainId } from '~/constants/chains'
import { useAppDispatch, useAppSelector } from '~/hooks/redux'
import { selectWeb3Chain, selectWeb3PublicClient } from '~/store/splitsSlice'
import {
  selectToken,
  tokensActions,
  ITokenMetadata,
  selectMultiToken,
} from '~/store/tokensSlice'
import { getAddress, shortenAddress } from '~/utils/addresses'
import { getTokenData, shouldDisplayTokenInBalances } from '~/utils/tokens'

export const useTokenMetadata: (
  address: string | null | undefined,
  chainId?: SupportedChainId,
) => ITokenMetadata | undefined = (address, chainId) => {
  const formattedAddress = address
    ? isAddress(address)
      ? getAddress(address)
      : undefined
    : undefined
  const appDispatch = useAppDispatch()
  const chain = useAppSelector(selectWeb3Chain)
  const token = useAppSelector((state) =>
    selectToken(state, formattedAddress, chainId ?? chain?.id),
  )
  const publicClient = useAppSelector(selectWeb3PublicClient)

  useEffect(() => {
    ;(async () => {
      if (formattedAddress && chain && publicClient && !token?.symbol) {
        if (!token?.price) {
          // If it's the first time we're displaying a token, check to see if we need
          // to fetch the price for it. If there's already a request in flight for this token,
          // tokensActions.addPricingCall will filter it out for us and won't send a duplicate.
          appDispatch(
            tokensActions.addPricingCall({
              chainId: chainId ?? chain.id,
              tokens: [formattedAddress],
            }),
          )
        }

        const tokenData = await getTokenData(
          chain.id,
          formattedAddress,
          publicClient,
        )
        if (tokenData) {
          appDispatch(
            tokensActions.loadMetadata({
              chainId: chain.id,
              address: formattedAddress,
              symbol: tokenData.symbol,
              decimals: tokenData.decimals,
            }),
          )
        }
      } else if (chain && formattedAddress === ADDRESS_ZERO && !token?.price) {
        // Extra helper to make sure we fetch price for native token. Should get
        // fetched right away on app load, but just in case there's an error or
        // anything odd there want to make sure we fetch it here if needed.
        appDispatch(
          tokensActions.addPricingCall({
            chainId: chain.id,
            tokens: [formattedAddress],
          }),
        )
      }
    })()
  }, [appDispatch, chain, publicClient, formattedAddress, token, chainId])

  return formattedAddress
    ? {
        symbol: token?.symbol ?? shortenAddress(formattedAddress).slice(0, 5),
        decimals: token?.decimals ?? 18,
        logoUri: token?.logoUri ?? '',
        validToken: token?.decimals !== undefined,
        price: token?.price,
        address: formattedAddress,
      }
    : undefined
}

export const useMultiTokenMetadata: (
  addresses: (string | null | undefined)[],
  chainId?: SupportedChainId,
) => (ITokenMetadata | undefined)[] = (addresses, chainId) => {
  const formattedAddresses = useMemo(
    () =>
      addresses.map((address) => {
        return address
          ? isAddress(address)
            ? getAddress(address)
            : undefined
          : undefined
      }),
    [addresses],
  )

  const appDispatch = useAppDispatch()
  const tokens = useAppSelector((state) =>
    selectMultiToken(state, formattedAddresses, chainId),
  )
  const publicClient = useAppSelector(selectWeb3PublicClient)

  useEffect(() => {
    ;(async () => {
      formattedAddresses.map(async (formattedAddress, index) => {
        const token = tokens.length > index ? tokens[index] : undefined
        if (formattedAddress && chainId && publicClient && !token?.symbol) {
          if (!token?.price) {
            // If it's the first time we're displaying a token, check to see if we need
            // to fetch the price for it. If there's already a request in flight for this token,
            // tokensActions.addPricingCall will filter it out for us and won't send a duplicate.
            appDispatch(
              tokensActions.addPricingCall({
                chainId: chainId,
                tokens: [formattedAddress],
              }),
            )
          }
          const tokenData = await getTokenData(
            chainId,
            formattedAddress,
            publicClient,
          )
          if (tokenData) {
            appDispatch(
              tokensActions.loadMetadata({
                chainId: chainId,
                address: formattedAddress,
                symbol: tokenData.symbol,
                decimals: tokenData.decimals,
              }),
            )
          }
        } else if (
          formattedAddress === ADDRESS_ZERO &&
          chainId &&
          !token?.price
        ) {
          // Extra helper to make sure we fetch native token price
          appDispatch(
            tokensActions.addPricingCall({
              chainId,
              tokens: [formattedAddress],
            }),
          )
        }
      })
    })()
  }, [appDispatch, chainId, publicClient, formattedAddresses, tokens])

  return useMemo(
    () =>
      formattedAddresses.map((formattedAddress, index) => {
        const token = tokens.length > index ? tokens[index] : undefined
        return formattedAddress
          ? {
              address: formattedAddress,
              symbol:
                token?.symbol ?? shortenAddress(formattedAddress).slice(0, 5),
              decimals: token?.decimals ?? 18,
              logoUri: token?.logoUri ?? '',
              validToken: token?.decimals !== undefined,
              price: token?.price,
            }
          : undefined
      }),
    [formattedAddresses, tokens],
  )
}

// For each token, whether a list of balances shows a row for it.
export const useAreTokensDisplayed = (
  tokens: string[],
  chainId: SupportedChainId,
): boolean[] => {
  const metadata = useMultiTokenMetadata(tokens, chainId)
  return tokens.map((token, index) =>
    shouldDisplayTokenInBalances(token, chainId, metadata[index]),
  )
}

export const useShouldDisplayTokenInBalances: (
  token: string,
  chainId: SupportedChainId,
) => boolean = (token, chainId) => {
  const tokenMetadata = useTokenMetadata(token, chainId)

  return shouldDisplayTokenInBalances(token, chainId, tokenMetadata)
}
