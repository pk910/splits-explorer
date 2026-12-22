import { useCallback, useEffect, useMemo, useRef, useState } from 'react'

import { useStore } from 'react-redux'
import { Log } from 'viem'
import { useConnectorClient } from 'wagmi'

import { loadAccountPreview, loadStatus } from '~/data'
import {
  ChainHead,
  TAIL_MAX_BLOCKS,
  TailAccount,
  TailClient,
  TailEntry,
  blockTimes,
  distributedSplits,
  eventKey,
  readHead,
  readStreamTokens,
  readTailLogs,
  tailEntries,
} from '~/data/tail'
import { useAppDispatch, useAppSelector } from '~/hooks/redux'
import { useEventHandlers } from '~/hooks/useEventHandler'
import { eventsActions, selectProcessedEvents } from '~/store/eventsSlice'
import {
  selectAccount,
  selectAccountLoadCount,
  splitsActions,
  selectWeb3ConnectedAddress,
  selectWeb3ConnectedChain,
} from '~/store/splitsSlice'
import { IAccount, IAccountEvent, IAccountType } from '~/types'
import { captureException } from '~/utils/errors'
import { getReadPublicClient } from '~/utils/requests'
import { isSplit } from '~/utils/splits'

import type { RootState } from '~/store/store'

// How often the blocks after the last ones read are asked for.
const REFRESH_MS = 60_000

// What has been done to one read of an account: which events of the tail
// were applied to its figures, and which events had been applied to an
// earlier read, whose effect the newer read no longer holds.
type Generation = { count: number; applied: Set<string>; stale: Set<string> }
const generations = new Map<string, Generation>()

// The keys under which events applied from the tail are remembered as
// processed. Any other processed event is one of the visitor's own
// transactions.
const appliedFromTail = new Set<string>()

// The key the handlers remember a processed event under.
const processedKey = (entry: TailEntry): string =>
  entry.log.transactionHash + Number(entry.log.logIndex)

const toLog = ({ log }: TailEntry): Log =>
  ({
    ...log,
    blockNumber: BigInt(log.blockNumber),
    logIndex: Number(log.logIndex),
  }) as unknown as Log

const tailAccountOf = (
  account: IAccountType | undefined,
): TailAccount | undefined => {
  if (!account || account.isPartial || account.isHeadOnly) return undefined
  const { chainId, address, type } = account
  const vesting = account.upstreamVesting
  if (isSplit(account))
    return {
      chainId,
      address,
      type,
      controller: account.controller,
      newPotentialController: account.newPotentialController,
      recipients: account.recipients.map((recipient) => recipient.address),
      vesting,
    }
  if (account.type === 'waterfall')
    return { chainId, address, type, token: account.token, vesting }
  if (account.type === 'vesting')
    return {
      chainId,
      address,
      type,
      beneficiary: account.beneficiary,
      streams: (account.streams ?? []).map(({ streamId, token }) => ({
        id: streamId,
        token,
      })),
    }
  if (account.type === 'swapper')
    return {
      chainId,
      address,
      type,
      beneficiary: account.beneficiary,
      tokenToBeneficiary: account.tokenToBeneficiary,
      vesting,
    }
  if (account.type === 'passThroughWallet')
    return {
      chainId,
      address,
      type,
      passThroughAccount: account.passThroughAccount,
      vesting,
    }
  return { chainId, address, type, vesting }
}

// The events of an account in the blocks the stored data does not cover
// yet, newest first, without those in `indexed`, the events the stored
// data lists (undefined while they are loading).
//
// Only with a wallet connected. The blocks are read when the account is on
// screen, after a transaction of the visitor, and once a minute while the
// page is visible; through the wallet if it is on the account's chain, and
// through the chain's public endpoint otherwise. The figures of the account
// move with the events as they do after the visitor's own transactions.
export const useActivityTail = (
  account: IAccount | undefined,
  indexed: IAccountEvent[] | undefined,
): IAccountEvent[] => {
  const dispatch = useAppDispatch()
  const store = useStore<RootState>()
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)
  const connectedChain = useAppSelector(selectWeb3ConnectedChain)
  const { data: walletClient } = useConnectorClient()
  const handlers = useEventHandlers()

  const loaded = useAppSelector((state) =>
    account
      ? selectAccount(state, account.address, account.chainId)
      : undefined,
  )
  const loadCount = useAppSelector((state) =>
    account
      ? selectAccountLoadCount(state, account.address, account.chainId)
      : 0,
  )
  // The account as the events need it. It changes with the account's
  // figures, which the events themselves move: compared by content.
  const tailAccountJson = JSON.stringify(
    connectedAddress ? (tailAccountOf(loaded) ?? null) : null,
  )
  const tailAccount = useMemo(
    () => JSON.parse(tailAccountJson) as TailAccount | null,
    [tailAccountJson],
  )
  const accountKey = account ? `${account.chainId}:${account.address}` : ''

  const [entries, setEntries] = useState<TailEntry[]>([])
  const progress = useRef<{
    key: string
    lastBlock?: number
    known?: ChainHead
    isReading: boolean
    readAt: number
  }>({ key: '', isReading: false, readAt: 0 })

  const read = useCallback(async () => {
    const state = progress.current
    if (!tailAccount || state.isReading || document.hidden) return
    state.isReading = true
    const key = `${tailAccount.chainId}:${tailAccount.address}`
    try {
      if (state.lastBlock === undefined || !state.known) {
        const status = (await loadStatus()).find(
          (chain) => chain.chainId === tailAccount.chainId,
        )
        if (!status || status.frozen) return
        state.known = { block: status.block, time: status.blockTime }
        state.lastBlock = status.block
      }
      const { known, lastBlock } = state
      const clients = [
        walletClient?.chain?.id === tailAccount.chainId
          ? (walletClient as unknown as TailClient)
          : undefined,
        getReadPublicClient(tailAccount.chainId) as unknown as TailClient,
      ].flatMap((client) => (client ? [client] : []))

      const readThrough = async (client: TailClient) => {
        const head = await readHead(client)
        // Nothing new, or too far behind to be a tail.
        if (head.block <= lastBlock) return
        if (head.block - lastBlock > TAIL_MAX_BLOCKS) return
        const logs = await readTailLogs(
          client,
          tailAccount,
          lastBlock + 1,
          head.block,
        )
        const streamTokens = await readStreamTokens(client, tailAccount, logs)
        // The fee of a split the account distributed is in the split's
        // stored file.
        const distributorFees = Object.fromEntries(
          await Promise.all(
            distributedSplits(tailAccount, logs).map(async (split) => {
              const stored = await loadAccountPreview(
                split,
                tailAccount.chainId,
              )
              return [
                split.toLowerCase(),
                stored?.type === 'split' ? stored.distributorFee : 0,
              ] as const
            }),
          ),
        )
        if (progress.current.key !== key) return
        state.lastBlock = head.block
        const read = tailEntries(tailAccount, logs, blockTimes(known, head), {
          streamTokens,
          distributorFees,
        })
        if (read.length > 0)
          setEntries((shown) => {
            const keys = new Set(shown.map(({ event }) => eventKey(event)))
            return [
              ...read.filter(({ event }) => !keys.has(eventKey(event))),
              ...shown,
            ]
          })
      }
      // A wallet that does not answer these: the chain's own endpoint.
      const [first, second] = clients
      await readThrough(first).catch((error) => {
        if (!second) throw error
        return readThrough(second)
      })
    } catch (error) {
      captureException(error)
    } finally {
      state.isReading = false
      state.readAt = Date.now()
    }
  }, [tailAccount, walletClient])

  // Another account: start over.
  useEffect(() => {
    progress.current = { key: accountKey, isReading: false, readAt: 0 }
    setEntries([])
  }, [accountKey])

  // Once the account is there, then once a minute while the page is
  // visible, and when it becomes visible after longer than that.
  useEffect(() => {
    if (!tailAccount) return
    read()
    const timer = setInterval(read, REFRESH_MS)
    const onVisible = () => {
      if (Date.now() - progress.current.readAt >= REFRESH_MS) read()
    }
    document.addEventListener('visibilitychange', onVisible)
    return () => {
      clearInterval(timer)
      document.removeEventListener('visibilitychange', onVisible)
    }
  }, [read, tailAccount])

  // After a transaction of the visitor: its events are processed by the
  // action that sent it, which shows here as a processed event that did
  // not come from the tail.
  const processed = useAppSelector(selectProcessedEvents)
  const ownProcessed = useMemo(
    () => Object.keys(processed).filter((key) => !appliedFromTail.has(key)),
    [processed],
  ).length
  const seenOwnProcessed = useRef(ownProcessed)
  useEffect(() => {
    if (ownProcessed > seenOwnProcessed.current) read()
    seenOwnProcessed.current = ownProcessed
  }, [ownProcessed, read])

  const indexedKeys = useMemo(
    () => indexed && new Set(indexed.map((event) => eventKey(event))),
    [indexed],
  )
  const fresh = useMemo(
    () =>
      indexedKeys
        ? entries.filter(({ event }) => !indexedKeys.has(eventKey(event)))
        : [],
    [entries, indexedKeys],
  )

  // Move the account's figures with the events, once per read of the
  // account. The handlers change the data of the connected chain.
  useEffect(() => {
    if (!tailAccount || !indexedKeys || fresh.length === 0) return
    if (connectedChain?.id !== tailAccount.chainId) return

    let generation = generations.get(accountKey)
    if (!generation || generation.count !== loadCount) {
      generation = {
        count: loadCount,
        applied: new Set(),
        stale: new Set(Object.keys(selectProcessedEvents(store.getState()))),
      }
      generations.set(accountKey, generation)
    }
    const { applied, stale } = generation
    const pending = fresh.filter(({ event }) => !applied.has(eventKey(event)))
    if (pending.length === 0) return

    const forgotten = pending.map(processedKey).filter((key) => stale.has(key))
    if (forgotten.length > 0) dispatch(eventsActions.forgetEvents(forgotten))
    forgotten.forEach((key) => stale.delete(key))
    pending.forEach((entry) => {
      applied.add(eventKey(entry.event))
      appliedFromTail.add(processedKey(entry))
    })

    const chainId = tailAccount.chainId
    const logs = pending.map(toLog)
    const type: IAccountType['type'] = tailAccount.type
    if (type === 'user') {
      handlers.handleWithdrawal(logs, chainId)
      handlers.handleWarehouseWithdrawal(logs, chainId)
    } else if (type === 'split') {
      handlers.handleDistributeToken(logs, chainId)
    } else if (type === 'waterfall') {
      logs.forEach((log) => handlers.handleWaterfallFunds(log))
    } else if (type === 'vesting') {
      // A new stream first, oldest first: a release needs its stream.
      pending
        .slice()
        .reverse()
        .forEach(({ event, log }) => {
          if (event.type !== 'CreateVestingStreamEvent') return
          dispatch(
            splitsActions.createVestingStream({
              address: tailAccount.address,
              streamId: Number(BigInt(log.topics[1])),
              startTime: event.timestamp,
              token: event.token,
              amount: event.amount,
            }),
          )
        })
      handlers.handleVestingReleaseFunds(logs)
    } else if (type !== 'passThroughWallet' && type !== 'swapper') {
      handlers.handleDistributeTokenV2(logs, chainId)
    }
    pending.forEach((entry) => {
      if (entry.event.type !== 'ControlTransferEvent') return
      const log = toLog(entry)
      if (type !== 'split') handlers.handleControlSplitTransferV2(log)
      else if (entry.event.action === 'initiate')
        handlers.handleInitiateSplitTransfer(log)
      else if (entry.event.action === 'cancel')
        handlers.handleCancelSplitTransfer(log)
      else handlers.handleControlSplitTransfer(log)
    })
  }, [
    accountKey,
    connectedChain,
    dispatch,
    fresh,
    handlers,
    indexedKeys,
    loadCount,
    store,
    tailAccount,
  ])

  return useMemo(() => fresh.map(({ event }) => event), [fresh])
}
