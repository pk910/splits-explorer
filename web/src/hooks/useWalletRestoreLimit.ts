import { useEffect, useRef } from 'react'

import { useAccount, useConfig } from 'wagmi'

import { WALLETCONNECT_PROJECT_ID } from '~/config'

// How long the wallet of an earlier visit may take to come back when a
// page opens. wagmi asks every wallet it knows in turn and waits for each
// answer without a limit, so one wallet that never answers would leave the
// page waiting for a connection forever.
const RESTORE_LIMIT_MS = 4000

const WALLETCONNECT_KEY_PREFIX = 'wc@2:'
const WALLETCONNECT_DATABASE = 'WALLET_CONNECT_V2_INDEXED_DB'

// What WalletConnect keeps in the browser between visits: its sessions
// and pairings.
const removeWalletConnectStorage = () => {
  try {
    Object.keys(localStorage)
      .filter((key) => key.startsWith(WALLETCONNECT_KEY_PREFIX))
      .forEach((key) => localStorage.removeItem(key))
    indexedDB.deleteDatabase(WALLETCONNECT_DATABASE)
  } catch {
    // A browser that keeps nothing has nothing to remove.
  }
}

// Gives up on a wallet connection that does not come back in time: the
// page goes on as not connected, and what was stored of the connection is
// removed so that the next visit does not wait for it again. A wallet that
// answers later is connected through the dialog as usual.
export const useWalletRestoreLimit = (): void => {
  const config = useConfig()
  const { status } = useAccount()

  // Whether the restoring has come to an end by itself.
  const hasEnded = useRef(false)
  const hasStarted = useRef(false)
  useEffect(() => {
    if (status === 'connecting' || status === 'reconnecting')
      hasStarted.current = true
    else if (status === 'connected' || hasStarted.current)
      hasEnded.current = true
  }, [status])

  useEffect(() => {
    // Without a project id there is no WalletConnect here, and nothing can
    // use what an earlier visit left of it.
    if (!WALLETCONNECT_PROJECT_ID) removeWalletConnectStorage()

    const timer = setTimeout(() => {
      const { status: current } = config.state
      if (hasEnded.current) return
      if (current !== 'connecting' && current !== 'reconnecting') return
      config.setState((state) => ({
        ...state,
        connections: new Map(),
        current: null,
        status: 'disconnected',
      }))
      config.storage?.removeItem('recentConnectorId')
      removeWalletConnectStorage()
    }, RESTORE_LIMIT_MS)
    return () => clearTimeout(timer)
  }, [config])
}
