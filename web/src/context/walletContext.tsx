'use client'

import React, {
  createContext,
  ReactNode,
  useCallback,
  useContext,
  useEffect,
  useState,
} from 'react'

import { useSplitsClient } from '@0xsplits/splits-sdk-react'
import { ExclamationTriangleIcon } from '@heroicons/react/24/outline'
import { useSearchParams } from 'next/navigation'
import { useLocalStorage } from 'react-use'
import {
  useAccount,
  useConnect,
  useDisconnect,
  usePublicClient,
  Connector,
  useWalletClient,
} from 'wagmi'
import { mainnet } from 'wagmi/chains'

import EmptyState from '~/components/EmptyState'
import LoadingIndicator from '~/components/LoadingIndicator'
import { NetworkDropdown } from '~/components/wallet/AccountMenu'
import { SPLITS_SDK_API_CONFIG } from '~/config'
import { CHAIN_INFO, SupportedChain } from '~/constants/chains'
import { useAppDispatch, useAppSelector } from '~/hooks/redux'
import { useAutoConnect } from '~/hooks/useAutoConnect'
import { useNetworkMatch } from '~/hooks/useNetworkMatch'
import { useWalletRestoreLimit } from '~/hooks/useWalletRestoreLimit'
import { selectTestnetModeInit, settingsActions } from '~/store/settingsSlice'
import {
  selectWeb3Chain,
  selectWeb3ConnectedAddress,
  selectWeb3ConnectedChain,
  selectWeb3WalletClient,
  selectWeb3SplitsClient,
  splitsActions,
} from '~/store/splitsSlice'
import { isSupportedChainId } from '~/utils'

type GlobalModalState = { isOpen: boolean; content: ReactNode }

type IWalletContext = {
  globalModalState: GlobalModalState
  setGlobalModalState: (state: GlobalModalState) => void
  disconnectWallet: () => void
  hasAttemptedAutoConnect: boolean
  setHasAttemptedAutoConnect: (hasAttempted: boolean) => void
}

const WalletContext = createContext<IWalletContext | undefined>(undefined)

export default function WalletContextComp({
  children,
}: {
  children: ReactNode
}): JSX.Element {
  const appDispatch = useAppDispatch()

  const {
    address: wagmiAccount,
    chain: wagmiChain,
    isConnecting,
    isReconnecting,
    status: wagmiStatus,
  } = useAccount()

  useWalletRestoreLimit()

  const isLoading =
    wagmiStatus === 'reconnecting' || wagmiStatus === 'connecting'
  const { connect } = useConnect()
  const { disconnect } = useDisconnect()

  const searchParams = useSearchParams()
  const chainIdParam = searchParams?.get('chainId')
  const routerChain = chainIdParam
    ? CHAIN_INFO[parseInt(chainIdParam)]?.viemChain
    : mainnet

  const publicClient = usePublicClient({
    chainId: routerChain?.id,
  })
  const wagmiPublicClient = usePublicClient({
    chainId: wagmiChain ? wagmiChain.id : mainnet.id,
  })
  const { data: wagmiWalletClient } = useWalletClient()

  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)
  const chain = useAppSelector(selectWeb3Chain)
  const connectedChain = useAppSelector(selectWeb3ConnectedChain)
  const walletClient = useAppSelector(selectWeb3WalletClient)
  const savedSplitsClient = useAppSelector(selectWeb3SplitsClient)
  const testnetMode = useAppSelector(selectTestnetModeInit)
  const [testnetModeLocal, setTestnetModeLocal] = useLocalStorage<boolean>(
    'splits.testnetMode',
    false,
  )

  // Load the saved testnet mode once, then save every change to it.
  useEffect(() => {
    if (testnetMode === undefined) {
      appDispatch(settingsActions.updateTestnetMode(testnetModeLocal ?? false))
    } else {
      setTestnetModeLocal(testnetMode)
    }
  }, [appDispatch, setTestnetModeLocal, testnetMode, testnetModeLocal])

  const [globalModalState, setGlobalModalState] = useState<GlobalModalState>({
    isOpen: false,
    content: null,
  })
  const [hasAttemptedAutoConnect, setHasAttemptedAutoConnect] = useState(false)

  const splitsClient = useSplitsClient({
    chainId:
      wagmiChain && isSupportedChainId(wagmiChain.id)
        ? wagmiChain.id
        : mainnet.id,
    publicClient: wagmiPublicClient,
    walletClient: wagmiWalletClient ? wagmiWalletClient : undefined,
    apiConfig: SPLITS_SDK_API_CONFIG,
  })

  const connectWallet = useCallback(
    (connector: Connector) => {
      connect({
        connector,
      })
    },
    [connect],
  )

  const abortAutoConnect = useAutoConnect({
    connectWallet,
    hasAttemptedAutoConnect,
    setHasAttemptedAutoConnect,
  })
  // Need to match the app network and connected network for Safe app
  useNetworkMatch()

  const disconnectWallet = useCallback(() => {
    disconnect()
  }, [disconnect])

  useEffect(() => {
    if (
      ((!isConnecting && !isLoading) || abortAutoConnect) &&
      !isReconnecting &&
      hasAttemptedAutoConnect
    ) {
      const walletClientNeedsUpdating =
        (walletClient && !wagmiWalletClient) ||
        (!walletClient && wagmiWalletClient) ||
        (walletClient &&
          wagmiWalletClient &&
          walletClient !== wagmiWalletClient) ||
        (walletClient &&
          splitsClient?._walletClient !== savedSplitsClient?._walletClient)
      if (!chain || chain?.id !== routerChain?.id) {
        appDispatch(
          splitsActions.loadWeb3({
            ...(isSupportedChainId(routerChain?.id) && {
              chain: routerChain as SupportedChain,
              connectedChain: wagmiChain,
              splitsClient,
            }),
            connectedAddress: wagmiAccount,
            publicClient,
            walletClient: wagmiWalletClient ? wagmiWalletClient : undefined,
          }),
        )
      } else if (
        (connectedAddress !== wagmiAccount || walletClientNeedsUpdating) &&
        !isConnecting &&
        !isLoading
      ) {
        appDispatch(
          splitsActions.updateAccount({
            connectedAddress: wagmiAccount,
            splitsClient,
            walletClient: wagmiWalletClient ? wagmiWalletClient : undefined,
          }),
        )
      } else if (connectedChain?.id !== wagmiChain?.id) {
        appDispatch(splitsActions.updateConnectedChain(wagmiChain))
      }
    }
  }, [
    appDispatch,
    chain,
    connectedChain?.id,
    wagmiChain,
    connectedAddress,
    wagmiAccount,
    publicClient,
    isConnecting,
    isReconnecting,
    isLoading,
    hasAttemptedAutoConnect,
    routerChain,
    walletClient,
    splitsClient,
    savedSplitsClient?._walletClient,
    wagmiWalletClient,
    abortAutoConnect,
  ])

  if (!routerChain) {
    return (
      <EmptyState
        fullScreen
        icon={<ExclamationTriangleIcon className="h-8 w-8 text-red-400" />}
        title={
          <div className="text-2xl">
            Unsupported Network: {' (' + chainIdParam + ')'}
          </div>
        }
      >
        <div className="flex flex-col items-center">
          <div className="mb-4">Please use a supported network: </div>

          <NetworkDropdown currentChainId={0} listOpening="bottom" />
        </div>
      </EmptyState>
    )
  }

  if (testnetMode === undefined) return <LoadingIndicator />

  return (
    <WalletContext.Provider
      value={{
        hasAttemptedAutoConnect,
        disconnectWallet,
        setHasAttemptedAutoConnect,
        globalModalState,
        setGlobalModalState,
      }}
    >
      {children}
    </WalletContext.Provider>
  )
}

export const useWallet: () => IWalletContext = () => {
  const context = useContext(WalletContext)
  if (!context) throw new Error('useWallet must be within WalletProvider')

  return context
}
