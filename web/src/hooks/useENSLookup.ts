import { useEffect, useState } from 'react'

import { toast } from 'sonner'
import { isAddress } from 'viem'
import { mainnet } from 'viem/chains'

import { useAppDispatch, useAppSelector } from '~/hooks/redux'
import { hasENSDomain, useLookupAddress, useLookupENS } from '~/hooks/useENS'
import { ensActions, selectEns, selectPendingEnsCall } from '~/store/ensSlice'
import { selectWeb3Chain } from '~/store/splitsSlice'

export const useENSLookup = (
  text: string,
  onValidEns: (address: string) => void,
  onInvalidEns: () => void,
  onValidAddressWithEns: (ens: string) => void,
): boolean => {
  const chainId = useAppSelector(selectWeb3Chain)?.id ?? mainnet.id
  const [isLoadingAddress, setIsLoadingAddress] = useState(false)
  const lookupENS = useLookupENS()
  const lookupAddress = useLookupAddress()
  const appDispatch = useAppDispatch()

  const ens = useAppSelector((state) =>
    selectEns(state, isAddress(text) ? text : undefined, chainId),
  )

  const isLoadingEns = useAppSelector((state) =>
    selectPendingEnsCall(state, isAddress(text) ? text : undefined, chainId),
  )

  useEffect(() => {
    let isCanceled = false
    ;(async () => {
      if (hasENSDomain(text)) {
        setIsLoadingAddress(true)
        try {
          const address = await lookupENS(text)
          if (isCanceled) return
          if (address) {
            onValidEns(address)
          } else {
            onInvalidEns()
          }
        } catch (e) {
          if (isCanceled) return
          toast.error(e.message)
        }
        setIsLoadingAddress(false)
      } else if (isAddress(text)) {
        appDispatch(ensActions.addEnsCall({ address: text, chainId }))
      }
    })()
    return () => {
      isCanceled = true
    }
  }, [
    text,
    onValidEns,
    onInvalidEns,
    onValidAddressWithEns,
    lookupAddress,
    lookupENS,
    chainId,
    appDispatch,
  ])

  useEffect(() => {
    if (ens) {
      onValidAddressWithEns(ens)
    }
  }, [ens, onValidAddressWithEns])

  return isLoadingAddress || isLoadingEns
}
