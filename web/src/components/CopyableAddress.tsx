import React, { useEffect } from 'react'

import { ExternalLink } from 'lucide-react'
import { mainnet } from 'viem/chains'

import Copyable from '~/components/Copyable'
import Tooltip from '~/components/Tooltip'
import { CHAIN_INFO, SupportedChainId } from '~/constants/chains'
import { useAppDispatch, useAppSelector } from '~/hooks/redux'
import { hasENSDomain } from '~/hooks/useENS'
import { ensActions, selectEns } from '~/store/ensSlice'
import { IAddress } from '~/types'
import {
  shortenAddress,
  getExplorerAddressLinkChainId,
} from '~/utils/addresses'

const CopyableAddress = ({
  address,
  chainId,
  shorten = true,
  useENS = false,
  copySuccessMessage,
}: {
  address: IAddress
  chainId?: SupportedChainId
  shorten?: boolean
  useENS?: boolean
  copySuccessMessage?: string
}) => {
  const appDispatch = useAppDispatch()
  const fallbackChainId = chainId ?? mainnet?.id
  const ens = useAppSelector((state) =>
    useENS ? selectEns(state, address, fallbackChainId) : undefined,
  )

  useEffect(() => {
    if (useENS) {
      appDispatch(ensActions.addEnsCall({ address, chainId: fallbackChainId }))
    }
  }, [address, appDispatch, fallbackChainId, useENS])

  const addressDisplay = shorten ? shortenAddress(address) : address

  return (
    <div className="flex space-x-2">
      <div className="inline-block">
        <Copyable textToCopy={address} copySuccessMessage={copySuccessMessage}>
          {useENS && ens && hasENSDomain(ens) ? ens : addressDisplay}
        </Copyable>
      </div>
      {chainId && (
        <div className="inline-block">
          <Tooltip content={`View on ${CHAIN_INFO[chainId].explorerName}`}>
            <a
              href={getExplorerAddressLinkChainId(address, chainId)}
              target="_blank"
              rel="noreferrer"
            >
              <ExternalLink className="w-4 text-gray-500" />
            </a>
          </Tooltip>
        </div>
      )}
    </div>
  )
}

export default CopyableAddress
