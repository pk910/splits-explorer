import { useEffect, useMemo, useState } from 'react'

import { SupportedChainId } from '~/constants/chains'
import { loadAccountPreview } from '~/data'
import { useAppDispatch } from '~/hooks/redux'
import { splitsActions } from '~/store/splitsSlice'
import { captureException } from '~/utils/errors'
import { isSplit } from '~/utils/splits'

// The splits whose settings have been read, by chain and address.
const read = new Set<string>()

// The splits somebody has a share in are known from that share alone:
// whether such a split is paused, who owns it and how it pays out is in the
// split's own file. This reads the files of the given splits, once each,
// and says which of them are known by now.
export const useUpstreamSplitSettings = (
  chainId: SupportedChainId,
  addresses: string[],
): Set<string> => {
  const dispatch = useAppDispatch()
  const wanted = useMemo(() => [...new Set(addresses)].sort(), [addresses])
  const key = wanted.join(',')
  const [known, setKnown] = useState<Set<string>>(
    () =>
      new Set(wanted.filter((address) => read.has(`${chainId}:${address}`))),
  )

  useEffect(() => {
    let isCurrent = true
    wanted
      .filter((address) => !read.has(`${chainId}:${address}`))
      .forEach((address) => {
        loadAccountPreview(address, chainId)
          .then((split) => {
            if (!isSplit(split)) return
            dispatch(
              splitsActions.setUpstreamSplitSettings({
                chainId,
                address: split.address,
                distributionsPaused: split.distributionsPaused,
                controller: split.controller,
                distributeDirection: split.distributeDirection,
              }),
            )
            read.add(`${chainId}:${address}`)
            if (isCurrent) setKnown((before) => new Set(before).add(address))
          })
          .catch(captureException)
      })
    return () => {
      isCurrent = false
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [chainId, dispatch, key])

  return known
}
