'use client'

import React, { createContext, useEffect, useMemo, useRef } from 'react'

import { getSplitMainAddress } from '@0xsplits/splits-sdk/constants'
import {
  passThroughWalletAbi,
  swapperAbi,
  ls1155CloneAbi,
  waterfallAbi,
  vestingAbi,
  splitMainEthereumAbi,
  splitAbi,
} from '@0xsplits/splits-sdk/constants/abi'
import { isEmpty, uniq } from 'lodash'
import { usePromise } from 'react-use'
import { toast } from 'sonner'
import { Log, createPublicClient, erc20Abi, webSocket } from 'viem'

import { ADDRESS_ZERO } from '~/constants/addresses'
import { CHAIN_INFO } from '~/constants/chains'
import { ZERO } from '~/constants/splits'
import { useAppDispatch, useAppSelector } from '~/hooks/redux'
import { debouncedReverseENSLookup } from '~/hooks/useENS'
import { useEventHandlers } from '~/hooks/useEventHandler'
import { useAllChainIds } from '~/hooks/utils'
import { ensActions, selectPendingEnsCalls } from '~/store/ensSlice'
import { selectProcessedEvents, eventsActions } from '~/store/eventsSlice'
import { selectTestnetMode } from '~/store/settingsSlice'
import {
  splitsActions,
  fetchAccountsById,
  selectVestingModuleAddresses,
  selectWaterfallModuleAddresses,
  selectLiquidSplitAddresses,
  selectSwapperAddresses,
  selectPassThroughWalletAddresses,
  selectSplitAddresses,
  selectWeb3Chain,
  selectWeb3ConnectedAddress,
  selectWeb3PublicClient,
} from '~/store/splitsSlice'
import { selectPendingTokensCalls } from '~/store/tokensSlice'
import { IAddress, IBalance } from '~/types'
import {
  fetchTransferredErc20s,
  fetchContractBalancesWithAlchemy,
} from '~/utils/account'
import { getAddress } from '~/utils/addresses'
import { getReadErc20Contract } from '~/utils/erc20'
import { captureException } from '~/utils/errors'
import { getReadPublicClient, isAlchemyPublicClient } from '~/utils/requests'
import { debouncedPriceLookup } from '~/utils/tokens'

const SplitsContext = createContext(undefined)

export default function SplitsContextComp({
  children,
}: {
  children: JSX.Element
}): JSX.Element {
  const mounted = usePromise()
  const appDispatch = useAppDispatch()

  const processed = useAppSelector(selectProcessedEvents)

  const chain = useAppSelector(selectWeb3Chain)
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)

  // Need to create our own websocket public client instead of useWebsocketPublicClient
  // due to bug in Viem
  const publicClient = useAppSelector(selectWeb3PublicClient)
  const websocketUrl =
    chain && CHAIN_INFO[chain.id].websocketUrls.length > 0
      ? CHAIN_INFO[chain.id].websocketUrls[0]
      : undefined
  const webSocketPublicClient = useMemo(() => {
    if (!chain || !websocketUrl) return

    return createPublicClient({
      transport: webSocket(websocketUrl),
      chain: CHAIN_INFO[chain.id].viemChain,
    })
  }, [chain, websocketUrl])
  const logsPublicClient = webSocketPublicClient
    ? webSocketPublicClient
    : publicClient

  const splitAddresses = useAppSelector(selectSplitAddresses)
  const vestingModuleAddresses = useAppSelector(selectVestingModuleAddresses)
  const waterfallModuleAddresses = useAppSelector(
    selectWaterfallModuleAddresses,
  )
  const liquidSplitAddresses = useAppSelector(selectLiquidSplitAddresses)
  const swapperAddresses = useAppSelector(selectSwapperAddresses)
  const passThroughWalletAddresses = useAppSelector(
    selectPassThroughWalletAddresses,
  )

  const ensPendingCalls = useAppSelector(selectPendingEnsCalls)

  const tokensPendingCalls = useAppSelector((state) =>
    selectPendingTokensCalls(state),
  )

  const {
    handleUpdateSplit,
    handleDistributeToken,
    handleInitiateSplitTransfer,
    handleCancelSplitTransfer,
    handleControlSplitTransfer,
    handleWithdrawal,
    handleSplitReceiveEth,
    handleSplitReceiveErc20,
    handleVestingReleaseFunds,
    handleCreateVestingStream,
    handleVestingReceiveEth,
    handleVestingReceiveErc20,
    handleWaterfallFunds,
    handleWaterfallReceiveEth,
    handleWaterfallReceiveErc20,
    handleLiquidSplitReceiveEth,
    handleLiquidSplitReceiveErc20,
    handleSwapperReceiveEth,
    handleSwapperReceiveErc20,
    handlePassThroughWalletReceiveEth,
    handlePassThroughWalletReceiveErc20,
  } = useEventHandlers()

  const processedEventsRef = useRef(processed)

  useEffect(() => {
    if (chain) {
      appDispatch(ensActions.clearEns())
    }
  }, [appDispatch, chain])

  useEffect(() => {
    processedEventsRef.current = processed
  }, [processed])
  const isEventProcessed = (event: Log) => {
    if (!event.transactionHash || !event.logIndex) return true
    return processedEventsRef.current[event.transactionHash + event.logIndex]
  }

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
          const rpcPublicClient = getReadPublicClient(chain.id)
          let tokenBalances: IBalance = {}

          if (isAlchemyPublicClient(rpcPublicClient)) {
            const { balances } = await fetchContractBalancesWithAlchemy(
              connectedAddress,
              chain.id,
            )
            tokenBalances = balances
          } else {
            const [ethBalance, erc20TokenMap] = await Promise.all([
              rpcPublicClient.getBalance({ address: connectedAddress }),
              fetchTransferredErc20s([connectedAddress], chain.id),
            ])
            if (isCanceled) return

            const userTokens = uniq(erc20TokenMap[connectedAddress] ?? [])
            tokenBalances = (
              await Promise.all(
                userTokens.map(async (token) => {
                  const erc20Contract = getReadErc20Contract({
                    address: getAddress(token),
                    publicClient: rpcPublicClient,
                  })

                  try {
                    // Ignore non erc20s
                    const [balance, ,] = await Promise.all([
                      erc20Contract.read.balanceOf([connectedAddress]),
                      erc20Contract.read.symbol(),
                      erc20Contract.read.decimals(),
                    ])
                    return [token, balance]
                  } catch {
                    return [token, undefined]
                  }
                }),
              )
            )
              .filter(([, balance]) => balance !== undefined)
              .reduce(
                (acc, [token, balance]) => {
                  const formattedToken = token as IAddress
                  const formattedBalance = balance as bigint
                  if (formattedBalance > ZERO)
                    acc[formattedToken] = formattedBalance
                  return acc
                },
                { [ADDRESS_ZERO]: ethBalance } as IBalance,
              )
          }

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

  // Watch for splitmain events
  useEffect(() => {
    if (!chain || !logsPublicClient) return

    const unwatch = logsPublicClient.watchContractEvent({
      address: getSplitMainAddress(chain.id),
      abi: splitMainEthereumAbi,
      eventName: 'UpdateSplit',
      onLogs: (logs) => handleUpdateSplit(logs[0]),
    })

    return () => unwatch()
  }, [handleUpdateSplit, chain, logsPublicClient])

  useEffect(() => {
    if (!chain || !logsPublicClient) return

    const unwatch = logsPublicClient.watchContractEvent({
      address: getSplitMainAddress(chain.id),
      abi: splitMainEthereumAbi,
      eventName: 'InitiateControlTransfer',
      onLogs: (logs) => handleInitiateSplitTransfer(logs[0]),
    })

    return () => unwatch()
  }, [handleInitiateSplitTransfer, logsPublicClient, chain])

  useEffect(() => {
    if (!chain || !logsPublicClient) return

    const unwatch = logsPublicClient.watchContractEvent({
      address: getSplitMainAddress(chain.id),
      abi: splitMainEthereumAbi,
      eventName: 'CancelControlTransfer',
      onLogs: (logs) => handleCancelSplitTransfer(logs[0]),
    })

    return () => unwatch()
  }, [handleCancelSplitTransfer, logsPublicClient, chain])

  useEffect(() => {
    if (!chain || !logsPublicClient) return

    const unwatch = logsPublicClient.watchContractEvent({
      address: getSplitMainAddress(chain.id),
      abi: splitMainEthereumAbi,
      eventName: 'ControlTransfer',
      onLogs: (logs) => handleControlSplitTransfer(logs[0]),
    })

    return () => unwatch()
  }, [handleControlSplitTransfer, logsPublicClient, chain])

  useEffect(() => {
    if (!chain || !logsPublicClient) return

    const unwatch = logsPublicClient.watchContractEvent({
      address: getSplitMainAddress(chain.id),
      abi: splitMainEthereumAbi,
      eventName: 'Withdrawal',
      onLogs: (logs) => handleWithdrawal(logs[0]),
    })

    return () => unwatch()
  }, [logsPublicClient, chain, handleWithdrawal])

  useEffect(() => {
    if (!chain || !logsPublicClient) return

    const unwatch = logsPublicClient.watchContractEvent({
      address: getSplitMainAddress(chain.id),
      abi: splitMainEthereumAbi,
      eventName: 'DistributeETH',
      onLogs: (logs) => handleDistributeToken(logs[0]),
    })

    return () => unwatch()
  }, [handleDistributeToken, logsPublicClient, chain])

  useEffect(() => {
    if (!chain || !logsPublicClient) return

    const unwatch = logsPublicClient.watchContractEvent({
      address: getSplitMainAddress(chain.id),
      abi: splitMainEthereumAbi,
      eventName: 'DistributeERC20',
      onLogs: (logs) => handleDistributeToken(logs[0]),
    })

    return () => unwatch()
  }, [handleDistributeToken, logsPublicClient, chain])

  // Watch for connected address erc20 transfers
  useEffect(() => {
    if (!logsPublicClient || !connectedAddress) return

    const unwatch = logsPublicClient.watchContractEvent({
      abi: erc20Abi,
      eventName: 'Transfer',
      args: {
        to: connectedAddress,
      },
      onLogs: (logs) => {
        const log = logs[0]
        if (isEventProcessed(log)) return
        appDispatch(eventsActions.processEvent(log))

        const token = log.address
        const amount = log.args.value

        if (!amount) return
        appDispatch(splitsActions.walletReceive({ [token]: amount }))
      },
    })

    return () => unwatch()
  }, [logsPublicClient, connectedAddress, appDispatch])

  // Watch for splits receive tokens
  const splitAddressesString = isEmpty(splitAddresses)
    ? ''
    : JSON.stringify(splitAddresses)
  useEffect(() => {
    if (!logsPublicClient || splitAddressesString === '') return

    const unwatch = logsPublicClient.watchContractEvent({
      address: JSON.parse(splitAddressesString),
      abi: splitAbi,
      eventName: 'ReceiveETH',
      onLogs: (logs) => handleSplitReceiveEth(logs[0]),
    })

    return () => unwatch()
  }, [logsPublicClient, splitAddressesString, handleSplitReceiveEth])

  useEffect(() => {
    if (!logsPublicClient || splitAddressesString === '') return

    const unwatch = logsPublicClient.watchContractEvent({
      abi: erc20Abi,
      eventName: 'Transfer',
      args: {
        to: JSON.parse(splitAddressesString),
      },
      onLogs: (logs) => handleSplitReceiveErc20(logs[0]),
    })

    return () => unwatch()
  }, [logsPublicClient, splitAddressesString, handleSplitReceiveErc20])

  // Watch for vesting module updates
  const vestingModuleAddressesString = isEmpty(vestingModuleAddresses)
    ? ''
    : JSON.stringify(vestingModuleAddresses)
  useEffect(() => {
    if (!logsPublicClient || vestingModuleAddressesString === '') return

    const unwatch = logsPublicClient.watchContractEvent({
      address: JSON.parse(vestingModuleAddressesString),
      abi: vestingAbi,
      eventName: 'ReleaseFromVestingStream',
      onLogs: (logs) => handleVestingReleaseFunds(logs[0]),
    })

    return () => unwatch()
  }, [
    logsPublicClient,
    vestingModuleAddressesString,
    handleVestingReleaseFunds,
  ])

  useEffect(() => {
    if (!logsPublicClient || vestingModuleAddressesString === '') return

    const unwatch = logsPublicClient.watchContractEvent({
      address: JSON.parse(vestingModuleAddressesString),
      abi: vestingAbi,
      eventName: 'CreateVestingStream',
      onLogs: (logs) => handleCreateVestingStream(logs[0]),
    })

    return () => unwatch()
  }, [
    logsPublicClient,
    vestingModuleAddressesString,
    handleCreateVestingStream,
  ])

  useEffect(() => {
    if (!logsPublicClient || vestingModuleAddressesString === '') return

    const unwatch = logsPublicClient.watchContractEvent({
      address: JSON.parse(vestingModuleAddressesString),
      abi: vestingAbi,
      eventName: 'ReceiveETH',
      onLogs: (logs) => handleVestingReceiveEth(logs[0]),
    })

    return () => unwatch()
  }, [logsPublicClient, vestingModuleAddressesString, handleVestingReceiveEth])

  useEffect(() => {
    if (!logsPublicClient || vestingModuleAddressesString === '') return

    const unwatch = logsPublicClient.watchContractEvent({
      abi: erc20Abi,
      eventName: 'Transfer',
      args: {
        to: JSON.parse(vestingModuleAddressesString),
      },
      onLogs: (logs) => handleVestingReceiveErc20(logs[0]),
    })

    return () => unwatch()
  }, [
    logsPublicClient,
    connectedAddress,
    vestingModuleAddressesString,
    handleVestingReceiveErc20,
  ])

  // Watch for waterfall module updates
  const waterfallModuleAddressesString = isEmpty(waterfallModuleAddresses)
    ? ''
    : JSON.stringify(waterfallModuleAddresses)
  useEffect(() => {
    if (!logsPublicClient || waterfallModuleAddressesString === '') return

    const unwatch = logsPublicClient.watchContractEvent({
      address: JSON.parse(waterfallModuleAddressesString),
      abi: waterfallAbi,
      eventName: 'WaterfallFunds',
      onLogs: (logs) => handleWaterfallFunds(logs[0]),
    })

    return () => unwatch()
  }, [logsPublicClient, waterfallModuleAddressesString, handleWaterfallFunds])

  useEffect(() => {
    if (!logsPublicClient || waterfallModuleAddressesString === '') return

    const unwatch = logsPublicClient.watchContractEvent({
      address: JSON.parse(waterfallModuleAddressesString),
      abi: waterfallAbi,
      eventName: 'ReceiveETH',
      onLogs: (logs) => handleWaterfallReceiveEth(logs[0]),
    })

    return () => unwatch()
  }, [
    logsPublicClient,
    waterfallModuleAddressesString,
    handleWaterfallReceiveEth,
  ])

  useEffect(() => {
    if (!logsPublicClient || waterfallModuleAddressesString === '') return

    const unwatch = logsPublicClient.watchContractEvent({
      abi: erc20Abi,
      eventName: 'Transfer',
      args: {
        to: JSON.parse(waterfallModuleAddressesString),
      },
      onLogs: (logs) => handleWaterfallReceiveErc20(logs[0]),
    })

    return () => unwatch()
  }, [
    logsPublicClient,
    connectedAddress,
    waterfallModuleAddressesString,
    handleWaterfallReceiveErc20,
  ])

  // Watch for liquid split updates
  const liquidSplitAddressesString = isEmpty(liquidSplitAddresses)
    ? ''
    : JSON.stringify(liquidSplitAddresses)
  useEffect(() => {
    if (!logsPublicClient || liquidSplitAddressesString === '') return

    const unwatch = logsPublicClient.watchContractEvent({
      address: JSON.parse(liquidSplitAddressesString),
      abi: ls1155CloneAbi,
      eventName: 'ReceiveETH',
      onLogs: (logs) => handleLiquidSplitReceiveEth(logs[0]),
    })

    return () => unwatch()
  }, [
    logsPublicClient,
    liquidSplitAddressesString,
    handleLiquidSplitReceiveEth,
  ])

  useEffect(() => {
    if (!logsPublicClient || liquidSplitAddressesString === '') return

    const unwatch = logsPublicClient.watchContractEvent({
      abi: erc20Abi,
      eventName: 'Transfer',
      args: {
        to: JSON.parse(liquidSplitAddressesString),
      },
      onLogs: (logs) => handleLiquidSplitReceiveErc20(logs[0]),
    })

    return () => unwatch()
  }, [
    logsPublicClient,
    connectedAddress,
    liquidSplitAddressesString,
    handleLiquidSplitReceiveErc20,
  ])

  // Watch for swapper updates
  const swapperAddressesString = isEmpty(swapperAddresses)
    ? ''
    : JSON.stringify(swapperAddresses)
  useEffect(() => {
    if (!logsPublicClient || swapperAddressesString === '') return

    const unwatch = logsPublicClient.watchContractEvent({
      address: JSON.parse(swapperAddressesString),
      abi: swapperAbi,
      eventName: 'ReceiveETH',
      onLogs: (logs) => handleSwapperReceiveEth(logs[0]),
    })

    return () => unwatch()
  }, [logsPublicClient, swapperAddressesString, handleSwapperReceiveEth])

  useEffect(() => {
    if (!logsPublicClient || swapperAddressesString === '') return

    const unwatch = logsPublicClient.watchContractEvent({
      abi: erc20Abi,
      eventName: 'Transfer',
      args: {
        to: JSON.parse(swapperAddressesString),
      },
      onLogs: (logs) => handleSwapperReceiveErc20(logs[0]),
    })

    return () => unwatch()
  }, [
    logsPublicClient,
    connectedAddress,
    swapperAddressesString,
    handleSwapperReceiveErc20,
  ])

  // Watch for pass through wallet updates
  const passThroughWalletAddressesString = isEmpty(passThroughWalletAddresses)
    ? ''
    : JSON.stringify(passThroughWalletAddresses)
  useEffect(() => {
    if (!logsPublicClient || passThroughWalletAddressesString === '') return

    const unwatch = logsPublicClient.watchContractEvent({
      address: JSON.parse(passThroughWalletAddressesString),
      abi: passThroughWalletAbi,
      eventName: 'ReceiveETH',
      onLogs: (logs) => handlePassThroughWalletReceiveEth(logs[0]),
    })

    return () => unwatch()
  }, [
    logsPublicClient,
    passThroughWalletAddressesString,
    handlePassThroughWalletReceiveEth,
  ])

  useEffect(() => {
    if (!logsPublicClient || passThroughWalletAddressesString === '') return

    const unwatch = logsPublicClient.watchContractEvent({
      abi: erc20Abi,
      eventName: 'Transfer',
      args: {
        to: JSON.parse(passThroughWalletAddressesString),
      },
      onLogs: (logs) => handlePassThroughWalletReceiveErc20(logs[0]),
    })

    return () => unwatch()
  }, [
    logsPublicClient,
    connectedAddress,
    passThroughWalletAddressesString,
    handlePassThroughWalletReceiveErc20,
  ])

  return (
    <SplitsContext.Provider value={undefined}>
      {children}
    </SplitsContext.Provider>
  )
}
