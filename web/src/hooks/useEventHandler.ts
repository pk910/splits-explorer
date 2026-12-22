import { useCallback } from 'react'

import {
  passThroughWalletAbi,
  swapperAbi,
  ls1155CloneAbi,
  waterfallAbi,
  vestingAbi,
  splitMainPolygonAbi,
  splitAbi,
  splitV2ABI,
  warehouseAbi,
} from '@0xsplits/splits-sdk/constants/abi'
import { Dictionary, omit } from 'lodash'
import { useStore } from 'react-redux'
import { Log, decodeEventLog, encodeEventTopics, erc20Abi } from 'viem'

import { ADDRESS_ZERO, TOKEN_BLACKLIST } from '~/constants/addresses'
import { SplitV2AbiETH, ZERO } from '~/constants/splits'
import { useAppDispatch, useAppSelector } from '~/hooks/redux'
import { eventsActions } from '~/store/eventsSlice'
import {
  fetchAccountsById as fetchAccountsByIdFromStore,
  receivePassThroughWalletTokens,
  receiveSwapperTokens,
  splitsActions,
  swapFunds,
  selectWeb3ConnectedAddress,
  selectWeb3Chain,
  selectWeb3PublicClient,
} from '~/store/splitsSlice'
import { IAddress, IBalance } from '~/types'
import { getSplitMainAbi } from '~/utils'
import { getAddress } from '~/utils/addresses'
import { safeDecodeEventLog } from '~/utils/events'
import { getNumberFromBigNumber } from '~/utils/numbers'
import { unwrapToken } from '~/utils/tokens'

import type { AppDispatch } from '~/store/store'

// A live event refreshes an account only if that account is the one on
// screen. An event on any other contract would otherwise load that
// contract's data, which nobody is looking at.
const isOnScreen = (address: string): boolean =>
  typeof window !== 'undefined' &&
  window.location.pathname
    .toLowerCase()
    .startsWith(`/accounts/${address.toLowerCase()}/`)

const fetchAccountsById =
  (data: Parameters<typeof fetchAccountsByIdFromStore>[0]) =>
  (dispatch: AppDispatch) => {
    const accounts = data.accounts.filter(({ address }) => isOnScreen(address))
    if (accounts.length > 0) {
      dispatch(fetchAccountsByIdFromStore({ ...data, accounts }))
    }
  }

export function useEventHandlers(): {
  handleUpdateSplit: (event: Log) => void
  handleDistributeToken: (event: Log | Log[], chainId?: number) => void
  handleDistributeTokenV2: (event: Log | Log[], chainId?: number) => void
  handleInitiateSplitTransfer: (event: Log) => void
  handleCancelSplitTransfer: (event: Log) => void
  handleControlSplitTransfer: (event: Log) => void
  handleControlSplitTransferV2: (event: Log) => void
  handleWithdrawal: (event: Log | Log[], chainId?: number) => void
  handleWarehouseWithdrawal: (event: Log | Log[], chainId?: number) => void
  handleSplitReceiveEth: (event: Log) => Promise<void>
  handleSplitV2ReceiveEth: (event: Log) => Promise<void>
  handleSplitReceiveErc20: (event: Log) => Promise<void>
  handleVestingReleaseFunds: (event: Log | Log[]) => void
  handleCreateVestingStream: (event: Log | Log[]) => Promise<void>
  handleVestingReceiveEth: (event: Log) => Promise<void>
  handleVestingReceiveErc20: (event: Log) => Promise<void>
  handleWaterfallFunds: (event: Log | Log[]) => Promise<void>
  handleRecoverNonWaterfallFunds: (event: Log | Log[]) => Promise<void>
  handleWaterfallReceiveEth: (event: Log) => Promise<void>
  handleWaterfallReceiveErc20: (event: Log) => Promise<void>
  handleLiquidSplitReceiveEth: (event: Log) => Promise<void>
  handleLiquidSplitReceiveErc20: (event: Log) => Promise<void>
  handleFlashFunds: (event: Log | Log[]) => Promise<void>
  handleSwapperExecCalls: (event: Log | Log[]) => Promise<void>
  handleSwapperPause: (event: Log | Log[]) => Promise<void>
  handleUpdateSwapperToken: (event: Log | Log[]) => Promise<void>
  handleUpdateSwapperBeneficiary: (event: Log | Log[]) => Promise<void>
  handleUpdateSwapperOracle: (event: Log | Log[]) => Promise<void>
  handleUpdateSwapperDefaultScaledOfferFactor: (
    event: Log | Log[],
  ) => Promise<void>
  handleUpdateSwapperPairOverrides: (event: Log | Log[]) => Promise<void>
  handleSwapperReceiveEth: (event: Log) => Promise<void>
  handleSwapperReceiveErc20: (event: Log) => Promise<void>
  handlePassThroughFunds: (event: Log | Log[]) => Promise<void>
  handlePassThroughWalletExecCalls: (event: Log | Log[]) => Promise<void>
  handlePassThroughWalletPause: (event: Log | Log[]) => Promise<void>
  handlePassThroughWalletReceiveEth: (event: Log) => Promise<void>
  handlePassThroughWalletReceiveErc20: (event: Log) => Promise<void>
} {
  // NOTE: this should be used extremely rarely
  const store = useStore()

  const appDispatch = useAppDispatch()
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)
  const chain = useAppSelector(selectWeb3Chain)
  const publicClient = useAppSelector(selectWeb3PublicClient)

  const isEventProcessed = useCallback(
    (event: Log) => {
      if (!event.transactionHash || typeof event.logIndex !== 'number')
        return true

      // Cannot get the timing to work out properly with the store updates and re-renders.
      // Need to access the store data directly in here to ensure we're getting
      // the updated values.
      // If we don't feel comfortable with this, will need to explore something other than
      // redux (can this be hosted in a context or something else?)
      const currentState = store.getState() as {
        events: { processed: Dictionary<boolean> }
      }
      const processed = currentState.events.processed

      return processed[event.transactionHash + event.logIndex]
    },
    [store],
  )

  const handleUpdateSplit = useCallback(
    (event: Log) => {
      if (!chain || !event.blockNumber || isEventProcessed(event)) return
      appDispatch(eventsActions.processEvent(event))

      const logV1 = safeDecodeEventLog({
        abi: getSplitMainAbi(chain.id),
        data: event.data,
        topics: event.topics,
      })

      const logV2Split = safeDecodeEventLog({
        abi: splitV2ABI,
        data: event.data,
        topics: event.topics,
      })

      if (logV1 && logV1.eventName === 'UpdateSplit')
        appDispatch(
          fetchAccountsById({
            accounts: [{ address: logV1.args.split, chainId: chain.id }],
            allowMissing: false,
          }),
        )
      else if (logV2Split && logV2Split.eventName === 'SplitUpdated')
        appDispatch(
          fetchAccountsById({
            accounts: [{ address: event.address, chainId: chain.id }],
            allowMissing: false,
          }),
        )
    },
    [chain, appDispatch, isEventProcessed],
  )

  const handleInitiateSplitTransfer = useCallback(
    (event) => {
      if (!chain || isEventProcessed(event)) return
      appDispatch(eventsActions.processEvent(event))

      const log = decodeEventLog({
        abi: splitMainPolygonAbi,
        data: event.data,
        topics: event.topics,
      })
      if (log.eventName !== 'InitiateControlTransfer') return

      appDispatch(
        splitsActions.initiateTransfer({
          address: log.args.split,
          newPotentialController: log.args.newPotentialController,
        }),
      )
    },
    [chain, appDispatch, isEventProcessed],
  )

  const handleCancelSplitTransfer = useCallback(
    (event) => {
      if (!chain || isEventProcessed(event)) return
      appDispatch(eventsActions.processEvent(event))

      const log = decodeEventLog({
        abi: splitMainPolygonAbi,
        data: event.data,
        topics: event.topics,
      })
      if (log.eventName !== 'CancelControlTransfer') return

      appDispatch(splitsActions.cancelTransfer(log.args.split))
    },
    [chain, appDispatch, isEventProcessed],
  )

  const handleControlSplitTransfer = useCallback(
    (event) => {
      if (!chain || isEventProcessed(event)) return
      appDispatch(eventsActions.processEvent(event))

      const log = decodeEventLog({
        abi: splitMainPolygonAbi,
        data: event.data,
        topics: event.topics,
      })
      if (log.eventName !== 'ControlTransfer') return

      appDispatch(
        splitsActions.transfer({
          address: log.args.split,
          controller: log.args.newController,
        }),
      )
    },
    [chain, appDispatch, isEventProcessed],
  )

  const handleControlSplitTransferV2 = useCallback(
    (event) => {
      if (!chain || isEventProcessed(event)) return
      appDispatch(eventsActions.processEvent(event))

      const log = decodeEventLog({
        abi: splitV2ABI,
        data: event.data,
        topics: event.topics,
      })
      if (log.eventName !== 'OwnershipTransferred') return

      appDispatch(
        splitsActions.transfer({
          address: getAddress(event.address),
          controller: log.args.newOwner,
        }),
      )
    },
    [chain, appDispatch, isEventProcessed],
  )

  const handleDistributeToken = useCallback(
    (eventOrEventArray, chainId) => {
      if (!chain && !chainId) return
      const eventTopics = [
        encodeEventTopics({
          abi: splitMainPolygonAbi,
          eventName: 'DistributeETH',
        })[0],
        encodeEventTopics({
          abi: splitMainPolygonAbi,
          eventName: 'DistributeERC20',
        })[0],
      ]

      const eventArray = (
        Array.isArray(eventOrEventArray)
          ? eventOrEventArray
          : [eventOrEventArray]
      ).filter((e) => eventTopics.includes(e.topics[0]))

      eventArray.map((event) => {
        if (isEventProcessed(event)) return
        appDispatch(eventsActions.processEvent(event))

        const log = decodeEventLog({
          abi: splitMainPolygonAbi,
          data: event.data,
          topics: event.topics,
        })
        if (
          log.eventName !== 'DistributeETH' &&
          log.eventName !== 'DistributeERC20'
        )
          return

        appDispatch(
          splitsActions.distributeFunds({
            address: log.args.split,
            token:
              log.eventName === 'DistributeERC20'
                ? log.args.token
                : ADDRESS_ZERO,
            amount: log.args.amount,
            distributor: log.args.distributorAddress,
            chainId: chainId ?? chain?.id,
          }),
        )
      })
    },
    [chain, appDispatch, isEventProcessed],
  )

  const handleDistributeTokenV2 = useCallback(
    (eventOrEventArray, chainId) => {
      if (!chain && !chainId) return
      const eventTopics = [
        encodeEventTopics({
          abi: splitV2ABI,
          eventName: 'SplitDistributed',
        })[0],
      ]

      const eventArray = (
        Array.isArray(eventOrEventArray)
          ? eventOrEventArray
          : [eventOrEventArray]
      ).filter((e) => eventTopics.includes(e.topics[0]))

      eventArray.map((event) => {
        if (isEventProcessed(event)) return
        appDispatch(eventsActions.processEvent(event))

        const log = decodeEventLog({
          abi: splitV2ABI,
          data: event.data,
          topics: event.topics,
        })
        if (log.eventName !== 'SplitDistributed') return

        appDispatch(
          splitsActions.distributeFunds({
            address: event.address,
            token: unwrapToken(log.args.token),
            amount: log.args.amount,
            distributor: log.args.distributor,
            chainId: chainId ?? chain?.id,
          }),
        )
      })
    },
    [chain, appDispatch, isEventProcessed],
  )

  const handleWarehouseWithdrawal = useCallback(
    (eventOrEventArray, chainId) => {
      if (!chain && !chainId) return
      const eventTopic = encodeEventTopics({
        abi: warehouseAbi,
        eventName: 'Withdraw',
      })[0]

      const eventArray = (
        Array.isArray(eventOrEventArray)
          ? eventOrEventArray
          : [eventOrEventArray]
      ).filter((e) => e.topics[0] === eventTopic)

      let owner: IAddress
      let token: IAddress
      let amount: bigint

      eventArray.map((event) => {
        if (isEventProcessed(event)) return
        appDispatch(eventsActions.processEvent(event))

        const log = decodeEventLog({
          abi: warehouseAbi,
          data: event.data,
          topics: event.topics,
        })
        if (log.eventName !== 'Withdraw') return

        owner = log.args.owner
        token = log.args.token
        amount = log.args.amount
        appDispatch(
          splitsActions.warehouseWithdrawal({
            address: owner,
            amount,
            token: unwrapToken(token),
            chainId: chainId ?? chain!.id,
          }),
        )
        // A token withdrawn to the connected wallet is in the wallet now.
        if (
          owner === connectedAddress &&
          (chainId ?? chain?.id) === chain?.id &&
          unwrapToken(token) !== ADDRESS_ZERO
        )
          appDispatch(
            splitsActions.walletReceive({ [unwrapToken(token)]: amount }),
          )
      })
    },
    [chain, connectedAddress, appDispatch, isEventProcessed],
  )

  const handleWithdrawal = useCallback(
    (eventOrEventArray, chainId) => {
      if (!chain && !chainId) return
      const eventTopic = encodeEventTopics({
        abi: splitMainPolygonAbi,
        eventName: 'Withdrawal',
      })[0]

      const eventArray = (
        Array.isArray(eventOrEventArray)
          ? eventOrEventArray
          : [eventOrEventArray]
      ).filter((e) => e.topics[0] === eventTopic)

      eventArray.map((event) => {
        if (isEventProcessed(event)) return
        appDispatch(eventsActions.processEvent(event))

        const log = decodeEventLog({
          abi: splitMainPolygonAbi,
          data: event.data,
          topics: event.topics,
        })
        if (log.eventName !== 'Withdrawal') return

        const tokens = log.args.tokens as string[]
        const withdrawAmountsPerToken = tokens.reduce(
          (acc, token, i) => {
            acc[token] = (acc[token] ?? ZERO) + log.args.tokenAmounts[i]
            return acc
          },
          {
            [ADDRESS_ZERO]: log.args.ethAmount,
          } as IBalance,
        )

        appDispatch(
          splitsActions.withdrawal({
            address: log.args.account,
            balances: withdrawAmountsPerToken,
            chainId: chainId ?? chain?.id,
          }),
        )
        // Tokens withdrawn to the connected wallet are in the wallet now.
        if (
          log.args.account === connectedAddress &&
          (chainId ?? chain?.id) === chain?.id
        )
          appDispatch(
            splitsActions.walletReceive(
              omit(withdrawAmountsPerToken, ADDRESS_ZERO),
            ),
          )
      })
    },
    [chain, connectedAddress, appDispatch, isEventProcessed],
  )

  const handleSplitReceiveEth = useCallback(
    async (event) => {
      if (!publicClient) return
      const address = getAddress(event.address)
      if (isEventProcessed(event)) return
      appDispatch(eventsActions.processEvent(event))

      const log = decodeEventLog({
        abi: splitAbi,
        data: event.data,
        topics: event.topics,
      })

      if (log.eventName !== 'ReceiveETH') return

      const amount = log.args.amount
      const sender = (
        await publicClient.getTransaction({ hash: event.transactionHash })
      ).from
      appDispatch(
        splitsActions.receiveAccountFunds({
          address,
          token: ADDRESS_ZERO,
          amount,
          isSender: sender === connectedAddress,
        }),
      )
    },
    [connectedAddress, publicClient, appDispatch, isEventProcessed],
  )

  const handleSplitV2ReceiveEth = useCallback(
    async (event) => {
      if (!publicClient) return
      const address = getAddress(event.address)
      if (isEventProcessed(event)) return
      appDispatch(eventsActions.processEvent(event))

      const log = decodeEventLog({
        abi: SplitV2AbiETH,
        data: event.data,
        topics: event.topics,
      })
      if (log.eventName !== 'ReceiveETH') return

      const amount = log.args.amount
      const sender = (
        await publicClient.getTransaction({ hash: event.transactionHash })
      ).from
      appDispatch(
        splitsActions.receiveAccountFunds({
          address,
          token: ADDRESS_ZERO,
          amount,
          isSender: sender === connectedAddress,
        }),
      )
    },
    [connectedAddress, publicClient, appDispatch, isEventProcessed],
  )

  const handleSplitReceiveErc20 = useCallback(
    async (event) => {
      if (!publicClient || !chain) return
      if (isEventProcessed(event)) return
      appDispatch(eventsActions.processEvent(event))

      const log = decodeEventLog({
        abi: erc20Abi,
        data: event.data,
        topics: event.topics,
      })
      if (log.eventName !== 'Transfer') return

      const address = log.args.to
      const token = getAddress(event.address)
      const amount = log.args.value
      const sender = (
        await publicClient.getTransaction({ hash: event.transactionHash })
      ).from

      if (TOKEN_BLACKLIST[chain.id]?.includes(token)) return

      appDispatch(
        splitsActions.receiveAccountFunds({
          address,
          token,
          amount,
          isSender: sender === connectedAddress,
        }),
      )
    },
    [connectedAddress, chain, publicClient, appDispatch, isEventProcessed],
  )

  const handleVestingReleaseFunds = useCallback(
    (eventOrEventArray) => {
      if (!chain) return

      const eventTopic = encodeEventTopics({
        abi: vestingAbi,
        eventName: 'ReleaseFromVestingStream',
      })[0]
      const events: Log[] = Array.isArray(eventOrEventArray)
        ? eventOrEventArray.filter((e) => e.topics[0] === eventTopic)
        : [eventOrEventArray]

      events.map((event) => {
        if (!event || isEventProcessed(event)) return

        const address = getAddress(event.address)
        if (isEventProcessed(event)) return
        appDispatch(eventsActions.processEvent(event))

        const log = decodeEventLog({
          abi: vestingAbi,
          data: event.data,
          topics: event.topics,
        })
        if (log.eventName !== 'ReleaseFromVestingStream') return

        const streamId = getNumberFromBigNumber(log.args.id, 0)
        const amount = log.args.amount
        appDispatch(
          splitsActions.releaseVestingFunds({
            address,
            streamId,
            amount,
          }),
        )
      })
    },
    [chain, appDispatch, isEventProcessed],
  )

  const handleCreateVestingStream = useCallback(
    async (eventOrEventArray) => {
      if (!publicClient || !chain) return

      const eventTopic = encodeEventTopics({
        abi: vestingAbi,
        eventName: 'CreateVestingStream',
      })[0]
      const events = Array.isArray(eventOrEventArray)
        ? eventOrEventArray.filter((e) => e.topics[0] === eventTopic)
        : [eventOrEventArray]

      await Promise.all(
        events.map(async (event) => {
          if (!event || isEventProcessed(event)) return
          appDispatch(eventsActions.processEvent(event))

          const address = getAddress(event.address)
          const block = await publicClient.getBlock(event.blockHash)

          const log = decodeEventLog({
            abi: vestingAbi,
            data: event.data,
            topics: event.topics,
          })
          if (log.eventName !== 'CreateVestingStream') return

          const streamId = getNumberFromBigNumber(log.args.id, 0)
          const token = log.args.token
          const amount = log.args.amount
          appDispatch(
            splitsActions.createVestingStream({
              address,
              streamId,
              startTime: Number(block.timestamp),
              token,
              amount,
            }),
          )
        }),
      )
    },
    [chain, publicClient, appDispatch, isEventProcessed],
  )

  const handleVestingReceiveEth = useCallback(
    async (event) => {
      if (!publicClient) return
      const address = getAddress(event.address)
      if (isEventProcessed(event)) return
      appDispatch(eventsActions.processEvent(event))

      const log = decodeEventLog({
        abi: vestingAbi,
        data: event.data,
        topics: event.topics,
      })
      if (log.eventName !== 'ReceiveETH') return

      const amount = log.args.amount
      const sender = (
        await publicClient.getTransaction({ hash: event.transactionHash })
      ).from
      appDispatch(
        splitsActions.receiveAccountFunds({
          address,
          token: ADDRESS_ZERO,
          amount,
          isSender: sender === connectedAddress,
        }),
      )
    },
    [connectedAddress, publicClient, appDispatch, isEventProcessed],
  )

  const handleVestingReceiveErc20 = useCallback(
    async (event) => {
      if (!publicClient || !chain) return
      if (isEventProcessed(event)) return
      appDispatch(eventsActions.processEvent(event))

      const log = decodeEventLog({
        abi: erc20Abi,
        data: event.data,
        topics: event.topics,
      })
      if (log.eventName !== 'Transfer') return

      const address = log.args.to
      const token = getAddress(event.address)
      const amount = log.args.value
      const sender = (
        await publicClient.getTransaction({ hash: event.transactionHash })
      ).from

      if (TOKEN_BLACKLIST[chain.id]?.includes(token)) return

      appDispatch(
        splitsActions.receiveAccountFunds({
          address,
          token,
          amount,
          isSender: sender === connectedAddress,
        }),
      )
    },
    [connectedAddress, chain, publicClient, appDispatch, isEventProcessed],
  )

  const handleWaterfallFunds = useCallback(
    async (eventOrEventArray) => {
      if (!chain) return

      const eventTopic = encodeEventTopics({
        abi: waterfallAbi,
        eventName: 'WaterfallFunds',
      })[0]
      const event = Array.isArray(eventOrEventArray)
        ? eventOrEventArray.filter((e) => e.topics[0] === eventTopic)?.[0]
        : eventOrEventArray
      if (!event || isEventProcessed(event)) return
      appDispatch(eventsActions.processEvent(event))

      const log = decodeEventLog({
        abi: waterfallAbi,
        data: event.data,
        topics: event.topics,
      })
      if (log.eventName !== 'WaterfallFunds') return

      const payouts = log.args.payouts
      const totalPayout = payouts.reduce((acc, payout) => {
        return acc + payout
      }, ZERO)

      appDispatch(
        splitsActions.distributeWaterfallFunds({
          address: getAddress(event.address),
          totalPayout,
        }),
      )
    },
    [chain, appDispatch, isEventProcessed],
  )

  const handleRecoverNonWaterfallFunds = useCallback(
    async (eventOrEventArray) => {
      const eventTopic = encodeEventTopics({
        abi: waterfallAbi,
        eventName: 'RecoverNonWaterfallFunds',
      })[0]
      const event = Array.isArray(eventOrEventArray)
        ? eventOrEventArray.filter((e) => e.topics[0] === eventTopic)?.[0]
        : eventOrEventArray
      if (!event || isEventProcessed(event)) return
      appDispatch(eventsActions.processEvent(event))

      const log = decodeEventLog({
        abi: waterfallAbi,
        data: event.data,
        topics: event.topics,
      })
      if (log.eventName !== 'RecoverNonWaterfallFunds') return

      const token = log.args.nonWaterfallToken
      const amount = log.args.amount

      appDispatch(
        splitsActions.recoverNonWaterfallFunds({
          address: getAddress(event.address),
          token,
          amount,
        }),
      )
    },
    [appDispatch, isEventProcessed],
  )

  const handleWaterfallReceiveEth = useCallback(
    async (event) => {
      if (!publicClient) return
      const address = getAddress(event.address)
      if (isEventProcessed(event)) return
      appDispatch(eventsActions.processEvent(event))

      const log = decodeEventLog({
        abi: waterfallAbi,
        data: event.data,
        topics: event.topics,
      })
      if (log.eventName !== 'ReceiveETH') return

      const amount = log.args.amount
      const sender = (
        await publicClient.getTransaction({ hash: event.transactionHash })
      ).from
      appDispatch(
        splitsActions.receiveAccountFunds({
          address,
          token: ADDRESS_ZERO,
          amount,
          isSender: sender === connectedAddress,
        }),
      )
    },
    [connectedAddress, publicClient, appDispatch, isEventProcessed],
  )

  const handleWaterfallReceiveErc20 = useCallback(
    async (event) => {
      if (!publicClient || !chain) return
      if (isEventProcessed(event)) return
      appDispatch(eventsActions.processEvent(event))

      const log = decodeEventLog({
        abi: erc20Abi,
        data: event.data,
        topics: event.topics,
      })
      if (log.eventName !== 'Transfer') return

      const address = log.args.to
      const token = getAddress(event.address)
      const amount = log.args.value
      const sender = (
        await publicClient.getTransaction({ hash: event.transactionHash })
      ).from

      if (TOKEN_BLACKLIST[chain.id]?.includes(token)) return

      appDispatch(
        splitsActions.receiveAccountFunds({
          address,
          token,
          amount,
          isSender: sender === connectedAddress,
        }),
      )
    },
    [connectedAddress, chain, publicClient, appDispatch, isEventProcessed],
  )

  const handleLiquidSplitReceiveEth = useCallback(
    async (event) => {
      if (!publicClient) return
      const address = getAddress(event.address)
      if (isEventProcessed(event)) return
      appDispatch(eventsActions.processEvent(event))

      const log = decodeEventLog({
        abi: ls1155CloneAbi,
        data: event.data,
        topics: event.topics,
      })
      if (log.eventName !== 'ReceiveETH') return

      const amount = log.args.amount
      const sender = (
        await publicClient.getTransaction({ hash: event.transactionHash })
      ).from
      appDispatch(
        splitsActions.receiveAccountFunds({
          address,
          token: ADDRESS_ZERO,
          amount,
          isSender: sender === connectedAddress,
        }),
      )
    },
    [connectedAddress, publicClient, appDispatch, isEventProcessed],
  )

  const handleLiquidSplitReceiveErc20 = useCallback(
    async (event) => {
      if (!publicClient || !chain) return
      if (isEventProcessed(event)) return
      appDispatch(eventsActions.processEvent(event))

      const log = decodeEventLog({
        abi: erc20Abi,
        data: event.data,
        topics: event.topics,
      })
      if (log.eventName !== 'Transfer') return

      const address = log.args.to
      const token = getAddress(event.address)
      const amount = log.args.value
      const sender = (
        await publicClient.getTransaction({ hash: event.transactionHash })
      ).from

      if (TOKEN_BLACKLIST[chain.id]?.includes(token)) return

      appDispatch(
        splitsActions.receiveAccountFunds({
          address,
          token,
          amount,
          isSender: sender === connectedAddress,
        }),
      )
    },
    [connectedAddress, chain, publicClient, appDispatch, isEventProcessed],
  )

  const handleFlashFunds = useCallback(
    async (eventOrEventArray) => {
      if (!chain) return
      const eventTopic = encodeEventTopics({
        abi: swapperAbi,
        eventName: 'Flash',
      })[0]

      const eventArray = (
        Array.isArray(eventOrEventArray)
          ? eventOrEventArray
          : [eventOrEventArray]
      ).filter((e) => e.topics[0] === eventTopic)

      eventArray.map((event) => {
        if (isEventProcessed(event)) return
        appDispatch(eventsActions.processEvent(event))

        const log = decodeEventLog({
          abi: swapperAbi,
          data: event.data,
          topics: event.topics,
        })
        if (log.eventName !== 'Flash') return

        const quoteParams = log.args.quoteParams
        const tokenToBeneficiary = log.args.tokenToBeneficiary
        const amountsToBeneficiary = log.args.amountsToBeneficiary
        const excessToBeneficiary = log.args.excessToBeneficiary

        appDispatch(
          swapFunds({
            address: getAddress(event.address),
            chainId: chain?.id,
            tokenToBeneficiary,
            excessToBeneficiary,
            amountsToBeneficiary,
            // TODO: pull out this type
            baseQuotes: quoteParams.map(
              (quoteParam: {
                quotePair: {
                  base: string
                  quote: string
                }
                baseAmount: bigint
              }) => {
                return {
                  token: quoteParam.quotePair.base,
                  amount: quoteParam.baseAmount,
                }
              },
            ),
            connectedAddress,
          }),
        )
      })
    },
    [connectedAddress, chain, appDispatch, isEventProcessed],
  )

  // Just refetches the whole swapper from the latest block. Too complicated to parse the event
  // data here
  const handleSwapperExecCalls = useCallback(
    async (eventOrEventArray) => {
      if (!chain) return
      const eventTopic = encodeEventTopics({
        abi: swapperAbi,
        eventName: 'ExecCalls',
      })[0]

      const eventArray = (
        Array.isArray(eventOrEventArray)
          ? eventOrEventArray
          : [eventOrEventArray]
      ).filter((e) => e.topics[0] === eventTopic)

      if (eventArray.length > 0) {
        const event = eventArray[0]
        appDispatch(
          fetchAccountsById({
            accounts: [
              {
                address: getAddress(event.address),
                chainId: chain.id,
              },
            ],
            allowMissing: false,
          }),
        )
      }
    },
    [chain, appDispatch],
  )

  const handleSwapperPause = useCallback(
    async (eventOrEventArray) => {
      if (!chain) return
      const eventTopic = encodeEventTopics({
        abi: swapperAbi,
        eventName: 'SetPaused',
      })[0]

      const eventArray = (
        Array.isArray(eventOrEventArray)
          ? eventOrEventArray
          : [eventOrEventArray]
      ).filter((e) => e.topics[0] === eventTopic)

      eventArray.map((event) => {
        if (isEventProcessed(event)) return
        appDispatch(eventsActions.processEvent(event))

        const log = decodeEventLog({
          abi: swapperAbi,
          data: event.data,
          topics: event.topics,
        })
        if (log.eventName !== 'SetPaused') return

        const paused = log.args.paused

        appDispatch(
          splitsActions.swapperPaused({
            address: getAddress(event.address),
            paused,
          }),
        )
      })
    },
    [chain, appDispatch, isEventProcessed],
  )

  const handleUpdateSwapperToken = useCallback(
    async (eventOrEventArray) => {
      if (!chain) return
      const eventTopic = encodeEventTopics({
        abi: swapperAbi,
        eventName: 'SetTokenToBeneficiary',
      })[0]

      const eventArray = (
        Array.isArray(eventOrEventArray)
          ? eventOrEventArray
          : [eventOrEventArray]
      ).filter((e) => e.topics[0] === eventTopic)

      eventArray.map((event) => {
        if (isEventProcessed(event)) return
        appDispatch(eventsActions.processEvent(event))

        const log = decodeEventLog({
          abi: swapperAbi,
          data: event.data,
          topics: event.topics,
        })
        if (log.eventName !== 'SetTokenToBeneficiary') return

        const tokenToBeneficiary = log.args.tokenToBeneficiary

        appDispatch(
          splitsActions.swapperUpdateToken({
            address: getAddress(event.address),
            tokenToBeneficiary,
          }),
        )
      })
    },
    [chain, appDispatch, isEventProcessed],
  )

  const handleUpdateSwapperBeneficiary = useCallback(
    async (eventOrEventArray) => {
      if (!chain) return
      const eventTopic = encodeEventTopics({
        abi: swapperAbi,
        eventName: 'SetBeneficiary',
      })[0]

      const eventArray = (
        Array.isArray(eventOrEventArray)
          ? eventOrEventArray
          : [eventOrEventArray]
      ).filter((e) => e.topics[0] === eventTopic)

      eventArray.map((event) => {
        if (isEventProcessed(event)) return
        appDispatch(eventsActions.processEvent(event))

        const log = decodeEventLog({
          abi: swapperAbi,
          data: event.data,
          topics: event.topics,
        })
        if (log.eventName !== 'SetBeneficiary') return

        const beneficiary = log.args.beneficiary

        appDispatch(
          splitsActions.swapperUpdateBeneficiary({
            address: getAddress(event.address),
            beneficiary,
          }),
        )
      })
    },
    [chain, appDispatch, isEventProcessed],
  )

  const handleUpdateSwapperOracle = useCallback(
    async (eventOrEventArray) => {
      if (!chain) return
      const eventTopic = encodeEventTopics({
        abi: swapperAbi,
        eventName: 'SetOracle',
      })[0]

      const eventArray = (
        Array.isArray(eventOrEventArray)
          ? eventOrEventArray
          : [eventOrEventArray]
      ).filter((e) => e.topics[0] === eventTopic)

      eventArray.map((event) => {
        if (isEventProcessed(event)) return
        appDispatch(eventsActions.processEvent(event))

        const log = decodeEventLog({
          abi: swapperAbi,
          data: event.data,
          topics: event.topics,
        })
        if (log.eventName !== 'SetOracle') return

        const oracle = log.args.oracle

        appDispatch(
          splitsActions.swapperUpdateOracle({
            address: getAddress(event.address),
            oracle,
          }),
        )
      })
    },
    [chain, appDispatch, isEventProcessed],
  )

  const handleUpdateSwapperDefaultScaledOfferFactor = useCallback(
    async (eventOrEventArray) => {
      if (!chain) return
      const eventTopic = encodeEventTopics({
        abi: swapperAbi,
        eventName: 'SetDefaultScaledOfferFactor',
      })[0]

      const eventArray = (
        Array.isArray(eventOrEventArray)
          ? eventOrEventArray
          : [eventOrEventArray]
      ).filter((e) => e.topics[0] === eventTopic)

      eventArray.map((event) => {
        if (isEventProcessed(event)) return
        appDispatch(eventsActions.processEvent(event))

        const log = decodeEventLog({
          abi: swapperAbi,
          data: event.data,
          topics: event.topics,
        })
        if (log.eventName !== 'SetDefaultScaledOfferFactor') return

        const defaultScaledOfferFactor = log.args.defaultScaledOfferFactor

        appDispatch(
          splitsActions.swapperUpdateDefaultScaledOfferFactor({
            address: getAddress(event.address),
            defaultScaledOfferFactor,
          }),
        )
      })
    },
    [chain, appDispatch, isEventProcessed],
  )

  const handleUpdateSwapperPairOverrides = useCallback(
    async (eventOrEventArray) => {
      if (!chain) return
      const eventTopic = encodeEventTopics({
        abi: swapperAbi,
        eventName: 'SetPairScaledOfferFactors',
      })[0]

      const eventArray = (
        Array.isArray(eventOrEventArray)
          ? eventOrEventArray
          : [eventOrEventArray]
      ).filter((e) => e.topics[0] === eventTopic)

      eventArray.map((event) => {
        if (isEventProcessed(event)) return
        appDispatch(eventsActions.processEvent(event))

        const log = decodeEventLog({
          abi: swapperAbi,
          data: event.data,
          topics: event.topics,
        })
        if (log.eventName !== 'SetPairScaledOfferFactors') return

        const scaledOfferFactorPairOverrides = log.args.params

        appDispatch(
          splitsActions.swapperUpdateScaledOfferFactorOverrides({
            address: getAddress(event.address),
            scaledOfferFactorOverrides: scaledOfferFactorPairOverrides,
          }),
        )
      })
    },
    [chain, appDispatch, isEventProcessed],
  )

  const handleSwapperReceiveEth = useCallback(
    async (event) => {
      if (!publicClient || !chain) return
      const address = getAddress(event.address)
      if (isEventProcessed(event)) return
      appDispatch(eventsActions.processEvent(event))

      const log = decodeEventLog({
        abi: swapperAbi,
        data: event.data,
        topics: event.topics,
      })
      if (log.eventName !== 'ReceiveETH') return

      const amount = log.args.amount
      const sender = (
        await publicClient.getTransaction({ hash: event.transactionHash })
      ).from
      appDispatch(
        receiveSwapperTokens({
          chainId: chain.id,
          address,
          token: ADDRESS_ZERO,
          amount,
          isSender: sender === connectedAddress,
          connectedAddress,
        }),
      )
    },
    [connectedAddress, chain, publicClient, appDispatch, isEventProcessed],
  )

  const handleSwapperReceiveErc20 = useCallback(
    async (event) => {
      if (!publicClient || !chain) return
      if (isEventProcessed(event)) return
      appDispatch(eventsActions.processEvent(event))

      const log = decodeEventLog({
        abi: erc20Abi,
        data: event.data,
        topics: event.topics,
      })
      if (log.eventName !== 'Transfer') return

      const address = log.args.to
      const token = getAddress(event.address)
      const amount = log.args.value
      const sender = (
        await publicClient.getTransaction({ hash: event.transactionHash })
      ).from

      if (TOKEN_BLACKLIST[chain.id]?.includes(token)) return

      appDispatch(
        receiveSwapperTokens({
          chainId: chain.id,
          address,
          token,
          amount,
          isSender: sender === connectedAddress,
          connectedAddress,
        }),
      )
    },
    [connectedAddress, chain, publicClient, appDispatch, isEventProcessed],
  )

  const handlePassThroughFunds = useCallback(
    async (eventOrEventArray) => {
      if (!chain) return
      const eventTopic = encodeEventTopics({
        abi: passThroughWalletAbi,
        eventName: 'PassThrough',
      })[0]
      const event = Array.isArray(eventOrEventArray)
        ? eventOrEventArray.filter((e) => e.topics[0] === eventTopic)?.[0]
        : eventOrEventArray
      if (!event || isEventProcessed(event)) return
      appDispatch(eventsActions.processEvent(event))

      // Just refetch the whole diversifier from latest block for now. It's tough
      // to handle the events separately since the order processed may not be correct
      appDispatch(
        fetchAccountsById({
          accounts: [
            {
              address: getAddress(event.address),
              chainId: chain.id,
            },
          ],
          allowMissing: false,
        }),
      )
    },
    [chain, appDispatch, isEventProcessed],
  )

  // Just refetches the whole pass through wallet from the latest block.
  // Too complicated to parse the event data here
  const handlePassThroughWalletExecCalls = useCallback(
    async (eventOrEventArray) => {
      if (!chain) return
      const eventTopic = encodeEventTopics({
        abi: passThroughWalletAbi,
        eventName: 'ExecCalls',
      })[0]

      const eventArray = (
        Array.isArray(eventOrEventArray)
          ? eventOrEventArray
          : [eventOrEventArray]
      ).filter((e) => e.topics[0] === eventTopic)

      if (eventArray.length > 0) {
        const event = eventArray[0]
        appDispatch(
          fetchAccountsById({
            accounts: [
              {
                address: getAddress(event.address),
                chainId: chain.id,
              },
            ],
            allowMissing: false,
          }),
        )
      }
    },
    [chain, appDispatch],
  )

  const handlePassThroughWalletPause = useCallback(
    async (eventOrEventArray) => {
      if (!chain) return
      const eventTopic = encodeEventTopics({
        abi: passThroughWalletAbi,
        eventName: 'SetPaused',
      })[0]

      const eventArray = (
        Array.isArray(eventOrEventArray)
          ? eventOrEventArray
          : [eventOrEventArray]
      ).filter((e) => e.topics[0] === eventTopic)

      eventArray.map((event) => {
        if (isEventProcessed(event)) return
        appDispatch(eventsActions.processEvent(event))

        const log = decodeEventLog({
          abi: passThroughWalletAbi,
          data: event.data,
          topics: event.topics,
        })
        if (log.eventName !== 'SetPaused') return

        const paused = log.args.paused

        appDispatch(
          splitsActions.passThroughWalletPaused({
            address: getAddress(event.address),
            paused,
          }),
        )
      })
    },
    [chain, appDispatch, isEventProcessed],
  )

  const handlePassThroughWalletReceiveEth = useCallback(
    async (event) => {
      if (!publicClient || !chain) return
      const address = getAddress(event.address)
      if (isEventProcessed(event)) return
      appDispatch(eventsActions.processEvent(event))

      const log = decodeEventLog({
        abi: passThroughWalletAbi,
        data: event.data,
        topics: event.topics,
      })
      if (log.eventName !== 'ReceiveETH') return

      const amount = log.args.amount
      const sender = (
        await publicClient.getTransaction({ hash: event.transactionHash })
      ).from

      appDispatch(
        receivePassThroughWalletTokens({
          chainId: chain.id,
          address,
          token: ADDRESS_ZERO,
          amount,
          isSender: sender === connectedAddress,
          connectedAddress,
        }),
      )
    },
    [connectedAddress, chain, publicClient, appDispatch, isEventProcessed],
  )

  const handlePassThroughWalletReceiveErc20 = useCallback(
    async (event) => {
      if (!publicClient || !chain) return
      if (isEventProcessed(event)) return
      appDispatch(eventsActions.processEvent(event))

      const log = decodeEventLog({
        abi: erc20Abi,
        data: event.data,
        topics: event.topics,
      })
      if (log.eventName !== 'Transfer') return

      const address = log.args.to
      const token = getAddress(event.address)
      const amount = log.args.value
      const sender = (
        await publicClient.getTransaction({ hash: event.transactionHash })
      ).from

      if (TOKEN_BLACKLIST[chain.id]?.includes(token)) return

      appDispatch(
        receivePassThroughWalletTokens({
          chainId: chain.id,
          address,
          token,
          amount,
          isSender: sender === connectedAddress,
          connectedAddress,
        }),
      )
    },
    [connectedAddress, chain, publicClient, appDispatch, isEventProcessed],
  )

  return {
    handleUpdateSplit,
    handleDistributeToken,
    handleInitiateSplitTransfer,
    handleCancelSplitTransfer,
    handleControlSplitTransfer,
    handleControlSplitTransferV2,
    handleWithdrawal,
    handleSplitReceiveEth,
    handleSplitV2ReceiveEth,
    handleSplitReceiveErc20,
    handleVestingReleaseFunds,
    handleCreateVestingStream,
    handleVestingReceiveEth,
    handleVestingReceiveErc20,
    handleWaterfallFunds,
    handleRecoverNonWaterfallFunds,
    handleWaterfallReceiveEth,
    handleWaterfallReceiveErc20,
    handleLiquidSplitReceiveEth,
    handleLiquidSplitReceiveErc20,
    handleFlashFunds,
    handleSwapperExecCalls,
    handleSwapperPause,
    handleUpdateSwapperToken,
    handleUpdateSwapperBeneficiary,
    handleUpdateSwapperOracle,
    handleUpdateSwapperDefaultScaledOfferFactor,
    handleUpdateSwapperPairOverrides,
    handleSwapperReceiveEth,
    handleSwapperReceiveErc20,
    handlePassThroughFunds,
    handlePassThroughWalletExecCalls,
    handlePassThroughWalletPause,
    handlePassThroughWalletReceiveEth,
    handlePassThroughWalletReceiveErc20,
    handleDistributeTokenV2,
    handleWarehouseWithdrawal,
  }
}
