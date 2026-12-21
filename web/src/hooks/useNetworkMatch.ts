import { useEffect } from 'react'

import { useConnect } from 'wagmi'

import { useAppSelector } from '~/hooks/redux'
import { useNavigation } from '~/hooks/useNavigation'
import { selectWeb3Chain, selectWeb3ConnectedChain } from '~/store/splitsSlice'

// Need to match the app network and connected network for Safe app
function useNetworkMatch(): void {
  const navigate = useNavigation()

  const appChain = useAppSelector(selectWeb3Chain)
  const connectedChain = useAppSelector(selectWeb3ConnectedChain)
  const appChainId = appChain?.id ?? 1
  const connectedChainId = connectedChain?.id ?? 1
  const { connectors } = useConnect()

  useEffect(() => {
    const safeConnector = connectors.find((c) => {
      const isSafeConnector = c.id === 'safe'
      return isSafeConnector && c.ready
    })

    if (safeConnector) {
      if (appChainId !== connectedChainId) {
        navigate(`/?chainId=${connectedChainId}`)
      }
    }
  }, [appChainId, connectedChainId, connectors, navigate])
}

export { useNetworkMatch }
