import { useCallback, useEffect, useMemo } from 'react'

import { debounce, endsWith, zipWith } from 'lodash'
import { usePromise } from 'react-use'
import { toast } from 'sonner'
import { isAddress } from 'viem'
import { normalize } from 'viem/ens'
import { mainnet } from 'wagmi/chains'

import { CHAIN_INFO, SupportedChainId } from '~/constants/chains'
import { useAppDispatch, useAppSelector } from '~/hooks/redux'
import {
  PendingCalls,
  ensActions,
  selectEns,
  selectEnsCache,
  selectEnsList,
} from '~/store/ensSlice'
import { selectWeb3Chain, selectWeb3PublicClient } from '~/store/splitsSlice'
import { IAccount, IAddress } from '~/types'
import { customStringify } from '~/utils'
import { getAddress, shortenAddress, shortenENS } from '~/utils/addresses'
import {
  ensPublicClient,
  getAccountsFromPendingCalls,
  reverseENSLookup,
  reverseRecords,
} from '~/utils/ens'

import type { AppDispatch } from '~/store/store'

export const hasENSDomain: (arg0: string) => boolean = (address) =>
  ['.eth', '.xyz', '.luxe', '.kred', '.art', '.club'].some((tld) =>
    endsWith(address, tld),
  )

export function useDisplayName(
  address?: IAddress,
  chainId: SupportedChainId = mainnet.id,
  shouldShorten = true,
) {
  const appDispatch = useAppDispatch()
  const ens = useAppSelector((state) => selectEns(state, address, chainId))

  const account = useMemo(
    () => (address ? { address, chainId } : undefined),
    [address, chainId],
  )
  useEffect(() => {
    if (account) {
      appDispatch(ensActions.addEnsCall(account))
    }
  }, [appDispatch, account])

  if (!address) return ''

  if (shouldShorten) {
    return shortenENS(ens) ?? shortenAddress(address)
  } else {
    return ens ?? address
  }
}

export function useDisplayNames(accounts: IAccount[], shouldShorten = true) {
  const appDispatch = useAppDispatch()

  // eslint-disable-next-line react-hooks/exhaustive-deps
  const memoizedAccounts = useMemo(() => accounts, [customStringify(accounts)])

  const ensList = useAppSelector((state) =>
    selectEnsList(state, memoizedAccounts),
  )

  useEffect(() => {
    memoizedAccounts.forEach((account) => {
      if (account.address) {
        appDispatch(ensActions.addEnsCall(account))
      }
    })
  }, [appDispatch, memoizedAccounts])

  const displayNames = memoizedAccounts.map((account, index) => {
    return account.address
      ? shouldShorten
        ? (shortenENS(ensList[index]) ?? shortenAddress(account.address))
        : (ensList[index] ?? account.address)
      : ''
  })

  return displayNames
}

export const useLookupAddress: () => (
  address: IAddress,
) => Promise<string | null | undefined> = () => {
  const appDispatch = useAppDispatch()
  const chain = useAppSelector(selectWeb3Chain)
  const mounted = usePromise()

  const ensCache = useAppSelector(selectEnsCache)

  return useCallback(
    async (address: IAddress) => {
      try {
        const checksumAddress = getAddress(address)
        const account = { address, chainId: mainnet.id }
        if (
          account.chainId in ensCache &&
          ensCache[account.chainId][checksumAddress]
        ) {
          return ensCache[account.chainId][checksumAddress]
        }

        const ensResults = await mounted(
          // TODO: multichain support
          reverseENSLookup([account]),
        )
        if (ensResults && ensResults[0]) {
          const ens = ensResults[0]
          appDispatch(ensActions.resolveEnsCall([{ account, ens }]))
          return ens
        }
      } catch {
        if (chain) {
          toast.error(`Error looking up ENS on ${chain.name}`)
        }
      }
    },
    [mounted, appDispatch, chain, ensCache],
  )
}

export const useLookupENS: (
  toastError?: boolean,
) => (
  ens: string,
  chainId?: SupportedChainId,
) => Promise<IAddress | undefined> = (toastError) => {
  const chain = useAppSelector(selectWeb3Chain)
  const publicClient = useAppSelector(selectWeb3PublicClient)
  const mounted = usePromise()

  return useCallback(
    async (ens, chainIdArg) => {
      const chainId = chainIdArg ?? chain?.id

      if (publicClient && ensPublicClient && chainId)
        try {
          // Step 1: chain forward resolution
          if (CHAIN_INFO[chainId].supportsEns) {
            const coinType = CHAIN_INFO[chainId].ensCoinType
            const address = await mounted(
              ensPublicClient.getEnsAddress({
                name: normalize(ens),
                coinType: BigInt(coinType),
              }),
            )
            if (address) return getAddress(address)
            if (chainId === mainnet.id) return
          }

          // Step 2: mainnet forward resolution
          const mainnetForwardAddress = await mounted(
            ensPublicClient.getEnsAddress({ name: normalize(ens) }),
          )
          if (!mainnetForwardAddress) return

          // Step 3a: mainnet smart contract check
          const [mainnetBytecode, chainBytecode] = await Promise.all([
            mounted(
              ensPublicClient.getBytecode({ address: mainnetForwardAddress }),
            ),
            mounted(
              publicClient.getBytecode({ address: mainnetForwardAddress }),
            ),
          ])
          if (mainnetBytecode || chainBytecode) return

          return getAddress(mainnetForwardAddress)
        } catch {
          if (toastError && chainId) {
            toast.error(`No ENS on ${CHAIN_INFO[chainId].label}`)
          }
        }
    },
    [publicClient, chain, mounted, toastError],
  )
}

export const debouncedReverseENSLookup = (
  mounted: ReturnType<typeof usePromise>,
  appDispatch: AppDispatch,
  pendingCalls: PendingCalls,
): ReturnType<typeof debounce> =>
  debounce(async () => {
    if (!reverseRecords) return
    const accounts = getAccountsFromPendingCalls(pendingCalls)

    const ensNames = await mounted(reverseENSLookup(accounts))
    if (!ensNames) return

    const ensMappings = zipWith(accounts, ensNames, (account, ens) => ({
      account,
      ens: ens,
    }))
    appDispatch(ensActions.resolveEnsCall(ensMappings))
  }, 500)

export const validateAddress =
  (
    chainId: SupportedChainId | undefined,
    otherRecipients: {
      address: string
    }[],
  ) =>
  (address: string): boolean | string => {
    const lowerCaseAddress = address.toLowerCase()
    if (
      otherRecipients.some((r) => r.address.toLowerCase() === lowerCaseAddress)
    )
      return 'Address in use'
    else if (hasENSDomain(address)) {
      if (chainId) return 'Searching for ENS...'
      else return 'ENS not supported on this network'
    }
    return isAddress(address) || 'Invalid address'
  }
