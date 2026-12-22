'use client'

import React, { createContext, useEffect } from 'react'

import { isEmpty } from 'lodash'
import { usePromise } from 'react-use'
import { toast } from 'sonner'

import { useAppDispatch, useAppSelector } from '~/hooks/redux'
import { debouncedReverseENSLookup } from '~/hooks/useENS'
import { useAllChainIds } from '~/hooks/utils'
import { ensActions, selectPendingEnsCalls } from '~/store/ensSlice'
import { selectTestnetMode } from '~/store/settingsSlice'
import {
  splitsActions,
  fetchAccountsById,
  selectWeb3Chain,
  selectWeb3ConnectedAddress,
} from '~/store/splitsSlice'
import { selectPendingTokensCalls } from '~/store/tokensSlice'
import { IBalance } from '~/types'
import { fetchWalletBalances } from '~/utils/account'
import { captureException } from '~/utils/errors'
import { debouncedPriceLookup } from '~/utils/tokens'

// Loads what the app needs for the connected wallet, and looks up the names
// and prices the pages ask for. Nothing here watches the chain: a
// transaction sent from the app is applied from its receipt by the action
// that sent it, and everyone else's arrive with the indexed data.
const SplitsContext = createContext(undefined)

export default function SplitsContextComp({
  children,
}: {
  children: JSX.Element
}): JSX.Element {
  const mounted = usePromise()
  const appDispatch = useAppDispatch()

  const chain = useAppSelector(selectWeb3Chain)
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)

  const ensPendingCalls = useAppSelector(selectPendingEnsCalls)

  const tokensPendingCalls = useAppSelector((state) =>
    selectPendingTokensCalls(state),
  )

  useEffect(() => {
    if (chain) {
      appDispatch(ensActions.clearEns())
    }
  }, [appDispatch, chain])

  useEffect(() => {
    let debouncedFn: ReturnType<typeof debouncedReverseENSLookup>
    if (!isEmpty(ensPendingCalls)) {
      debouncedFn = debouncedReverseENSLookup(
        mounted,
        appDispatch,
        ensPendingCalls,
      )
      debouncedFn()
    }
    return () => debouncedFn?.cancel()
  }, [appDispatch, mounted, chain, ensPendingCalls])

  useEffect(() => {
    let debouncedFn: ReturnType<typeof debouncedPriceLookup> | undefined =
      undefined

    if (!isEmpty(tokensPendingCalls)) {
      debouncedFn = debouncedPriceLookup(
        mounted,
        appDispatch,
        tokensPendingCalls,
        (e) => {
          captureException(e)
          toast.error(`Error finding token price: ${e.message ?? e.toString()}`)
        },
      )
      debouncedFn()
    }
    return () => {
      if (debouncedFn) {
        debouncedFn.cancel()
      }
    }
  }, [appDispatch, mounted, chain, tokensPendingCalls])

  // Load connected user tokens
  useEffect(() => {
    let isCanceled = false
    ;(async () => {
      if (connectedAddress && chain) {
        try {
          // One multicall for all tokens of the token list. (Upstream read
          // balance, symbol and decimals of every token in a call of its
          // own, which is hundreds of requests on a public endpoint.)
          const tokenBalances: IBalance = await fetchWalletBalances(
            connectedAddress,
            chain.id,
          )

          if (isCanceled) return
          appDispatch(splitsActions.loadWallet(tokenBalances))
        } catch (e) {
          captureException(e)
          if (isCanceled) return
          toast.error('Error loading wallet balances')
        }
      }
    })()
    return () => {
      isCanceled = true
    }
  }, [connectedAddress, chain, appDispatch])

  const allChainIds = useAllChainIds()
  const testnetMode = useAppSelector(selectTestnetMode)

  // Fetch current connected account data
  useEffect(() => {
    let isCanceled = false
    ;(async () => {
      if (connectedAddress) {
        try {
          appDispatch(
            fetchAccountsById({
              accounts: allChainIds.map((chainId) => ({
                chainId,
                address: connectedAddress,
              })),
              allowMissing: true,
            }),
          )
        } catch (e) {
          captureException(e)
          if (isCanceled) return
          toast.error('Error loading connected account')
        }
      }
    })()
    return () => {
      isCanceled = true
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [testnetMode, connectedAddress, appDispatch])

  return (
    <SplitsContext.Provider value={undefined}>
      {children}
    </SplitsContext.Provider>
  )
}
