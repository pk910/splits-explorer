// Modified from: https://github.com/safe-global/safe-apps-sdk/tree/master/packages/safe-apps-wagmi

import { useEffect, useState } from 'react'

import { useLocalStorage } from 'react-use'
import { useConnect, Connector } from 'wagmi'

import { useAppSelector } from '~/hooks/redux'
import { selectWeb3ConnectedAddress } from '~/store/splitsSlice'

const AUTOCONNECTED_CONNECTOR_IDS = ['safe']
const ABORT_AUTOCONNECT_TIMEOUT = 5000

function useAutoConnect({
  connectWallet,
  hasAttemptedAutoConnect,
  setHasAttemptedAutoConnect,
}: {
  connectWallet: (connector: Connector) => void
  hasAttemptedAutoConnect: boolean
  setHasAttemptedAutoConnect: (hasAttempted: boolean) => void
}): boolean {
  const [wagmiConnected] = useLocalStorage('wagmi.connected')
  const [wagmiWallet] = useLocalStorage('wagmi.wallet')

  const [abortAutoConnect, setAbortAutoConnect] = useState(false)

  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)
  const { connectors } = useConnect()

  useEffect(() => {
    if (connectedAddress) return

    let didConnect = false

    AUTOCONNECTED_CONNECTOR_IDS.forEach((connector) => {
      const connectorInstance = connectors.find(
        (c) => c.id === connector && c.ready,
      )

      if (connectorInstance) {
        didConnect = true
        connectWallet(connectorInstance)
      }
    })

    // Can attempt gnosis connection multiple times per session (if
    // they try to logout), but can attempt other auto connects only
    // once per session
    if (hasAttemptedAutoConnect) return

    let abortTimer: ReturnType<typeof setTimeout>

    if (!didConnect) {
      if (wagmiConnected) {
        const connectorInstance = connectors.find((c) => {
          return c.id === wagmiWallet && c.ready
        })

        if (connectorInstance) {
          connectWallet(connectorInstance)
          abortTimer = setTimeout(() => {
            setAbortAutoConnect(true)
          }, ABORT_AUTOCONNECT_TIMEOUT)
        }
      }
    }

    setHasAttemptedAutoConnect(true)
    return () => {
      if (abortTimer) {
        clearTimeout(abortTimer)
      }
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [connectedAddress])

  return abortAutoConnect
}

export { useAutoConnect }
