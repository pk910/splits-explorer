import React, { useEffect, useMemo, useRef, useState } from 'react'

import { Dialog } from '@headlessui/react'
import { PlusIcon, XMarkIcon } from '@heroicons/react/20/solid'
import { isAddress } from 'viem'

import Modal from '~/components/Modal'
import { ChildSegment } from '~/components/Segment'
import TokenLogo from '~/components/TokenLogo'
import Button from '~/components/ui/button'
import { isNativeAlias } from '~/constants/addresses'
import { CHAIN_INFO } from '~/constants/chains'
import { reportTokens } from '~/data/hint'
import { PRICE_MAX_AGE_SECONDS, loadPriceEntries } from '~/data/prices'
import {
  ScanClient,
  ScanProgress,
  lookUpToken,
  scanBalances,
} from '~/data/tokenScan'
import { useAppDispatch } from '~/hooks/redux'
import useParseTokens from '~/hooks/useParseTokens'
import { useTokenMetadata } from '~/hooks/useTokens'
import {
  BALANCE_FILTER_UNPRICED,
  BALANCE_FILTER_ZERO,
  useBalanceFilters,
} from '~/hooks/utils'
import { splitsActions } from '~/store/splitsSlice'
import { tokensActions } from '~/store/tokensSlice'
import { IAccountType, IAddress, IBalance, IUser } from '~/types'
import { isTestnet } from '~/utils'
import { getLoadedAccountTokensList } from '~/utils/account'
import { getAddress } from '~/utils/addresses'
import { displayBigNumber } from '~/utils/display'
import { captureException } from '~/utils/errors'
import { displayTokenValue } from '~/utils/pricing'
import { getReadPublicClient } from '~/utils/requests'
import { isSplit } from '~/utils/splits'

type Contract = Exclude<IAccountType, IUser>

const ZERO_ADDRESS = `0x${'0'.repeat(40)}`

const count = (n: number): string =>
  `${n.toLocaleString()} ${n === 1 ? 'token' : 'tokens'}`

const SECTION_TITLE = 'text-xs font-medium'
const NOTE = 'text-xs/5 text-gray-500 dark:text-gray-400'
const FAILURE = 'text-xs/5 text-red-500 dark:text-red-400'

// One token that was found: image, symbol, amount and value. Where the
// filter of the balances keeps it from showing on the page, the row says
// so and offers to change that.
const AddedRow = ({
  account,
  token,
  amount,
}: {
  account: Contract
  token: string
  amount: bigint
}): JSX.Element => {
  const { chainId } = account
  const metadata = useTokenMetadata(token, chainId)
  const { parseTokenToCurrency, hasPrice } = useParseTokens()
  const { selected, setSelected, showZero, showUnpriced } = useBalanceFilters()

  const value = parseTokenToCurrency(token, amount, chainId)
  const isPriced = hasPrice(token, chainId)
  // The filter belongs to the balance card of a split.
  const hiddenBy = !isSplit(account)
    ? undefined
    : !isPriced
      ? !showUnpriced && metadata?.price !== undefined
        ? BALANCE_FILTER_UNPRICED
        : undefined
      : !showZero && value < 0.01
        ? BALANCE_FILTER_ZERO
        : undefined

  return (
    <div className="flex items-center justify-between gap-3 py-1.5 text-sm">
      <div className="flex min-w-0 items-center gap-2">
        <TokenLogo tokenMetadata={metadata} size={20} />
        <div className="truncate">
          {displayBigNumber({ amount, tokenDecimals: metadata?.decimals })}{' '}
          {metadata?.symbol}
        </div>
      </div>
      <div className="shrink-0 text-right">
        {hiddenBy ? (
          <span className={NOTE}>
            hidden by the filter ·{' '}
            <button
              className="underline underline-offset-2 focus:outline-none"
              onClick={() => setSelected([...selected, hiddenBy])}
            >
              show
            </button>
          </span>
        ) : (
          <span className="text-gray-500 dark:text-gray-400">
            {displayTokenValue(value, isPriced)}
          </span>
        )}
      </div>
    </div>
  )
}

type Outcome = { text: string; isFailure?: boolean }

// What the contract holds of the chain's own currency: a token that
// reports exactly that amount is the currency under a token address.
// Undefined if the node does not say.
const nativeBalanceOf = (
  client: ScanClient,
  address: IAddress,
): Promise<bigint | undefined> =>
  client.getBalance({ address }).catch(() => undefined)

const MissingTokensModal = ({
  account,
  added,
  onAdded,
  onClose,
}: {
  account: Contract
  // What was found during this visit, by token.
  added: IBalance
  onAdded: (found: IBalance) => void
  onClose: () => void
}): JSX.Element => {
  const { address, chainId } = account
  const dispatch = useAppDispatch()
  const network = CHAIN_INFO[chainId].label
  const hasPrices = !isTestnet(chainId)

  // A split keeps one unit of every token back; the rest can be
  // distributed.
  const usable = (balance: bigint): bigint =>
    isSplit(account) ? balance - 1n : balance

  // The tokens of the chain worth asking about: those with a price that is
  // not too old, without the chain's own currency and without what the
  // page shows already.
  const [candidates, setCandidates] = useState<IAddress[]>()
  useEffect(() => {
    if (!hasPrices) return
    let isCurrent = true
    loadPriceEntries(chainId)
      .then((listed) => {
        if (!isCurrent) return
        const now = Date.now() / 1000
        setCandidates(
          (listed?.prices ?? [])
            .filter(
              ({ token, time }) =>
                token !== ZERO_ADDRESS &&
                !isNativeAlias(chainId, token) &&
                now - time <= PRICE_MAX_AGE_SECONDS,
            )
            .map(({ token }) => getAddress(token) as IAddress),
        )
      })
      .catch((error) => {
        captureException(error)
        if (isCurrent) setCandidates([])
      })
    return () => {
      isCurrent = false
    }
  }, [chainId, hasPrices])

  // Shows the balances with the others and reports the tokens the store
  // does not name for the contract.
  const take = (found: IBalance) => {
    const tokens = Object.keys(found)
    if (tokens.length === 0) return
    // What the store names for the contract apart from its balances: a
    // balance on the page may come from the app's own list of tokens.
    const named = new Set(
      [
        ...getLoadedAccountTokensList({ ...account, balances: {} }),
        ...(account.balanceTokens ?? []),
      ].map((token) => token.toLowerCase()),
    )
    dispatch(
      splitsActions.addFoundBalances({ chainId, address, balances: found }),
    )
    onAdded(found)
    reportTokens(
      chainId,
      address,
      tokens.filter((token) => !named.has(token.toLowerCase())),
    )
  }

  const [progress, setProgress] = useState<ScanProgress>()
  const [outcome, setOutcome] = useState<Outcome>()
  const [unread, setUnread] = useState<IAddress[]>([])
  const controller = useRef<AbortController>()
  // Leaving the dialog calls a running search off.
  useEffect(() => () => controller.current?.abort(), [])

  const search = async (tokens: IAddress[]) => {
    if (progress) return
    const run = new AbortController()
    controller.current = run
    setOutcome(undefined)
    setUnread([])
    setProgress({ checked: 0, total: tokens.length })
    const client = getReadPublicClient(chainId) as unknown as ScanClient
    const result = await scanBalances(client, address, tokens, {
      signal: run.signal,
      onProgress: setProgress,
      nativeBalance: await nativeBalanceOf(client, address),
    })
    const found = Object.fromEntries(
      Object.entries(result.found)
        .map(([token, balance]) => [token, usable(balance)] as const)
        .filter(([, balance]) => balance > 0n),
    )
    take(found)
    const foundCount = Object.keys(found).length
    const foundText =
      foundCount > 0
        ? `Found ${count(foundCount)} — added to the balances.`
        : 'No further tokens found.'
    setUnread(result.unread)
    setProgress(undefined)
    if (run.signal.aborted) return
    setOutcome(
      result.failed > 0
        ? {
            text: `${count(result.failed)} of ${result.total.toLocaleString()} could not be read. ${foundCount > 0 ? foundText : ''}`,
            isFailure: true,
          }
        : { text: foundText },
    )
  }

  const shown = useMemo(
    () =>
      new Set(
        Object.keys(account.balances).map((token) => token.toLowerCase()),
      ),
    [account.balances],
  )
  const toSearch = (candidates ?? []).filter(
    (token) => !shown.has(token.toLowerCase()),
  )

  const [named, setNamed] = useState('')
  const [isLookingUp, setIsLookingUp] = useState(false)
  const [namedOutcome, setNamedOutcome] = useState<Outcome>()
  const typed = named.trim()
  const isWellFormed = isAddress(typed)

  const addNamed = async () => {
    if (isLookingUp || !isWellFormed) return
    setIsLookingUp(true)
    setNamedOutcome(undefined)
    try {
      const checksummed = getAddress(typed) as IAddress
      const client = getReadPublicClient(chainId) as unknown as ScanClient
      const result = isNativeAlias(chainId, checksummed)
        ? ({ kind: 'native' } as const)
        : await lookUpToken(
            client,
            address,
            checksummed,
            await nativeBalanceOf(client, address),
          )
      if (result.kind === 'native')
        setNamedOutcome({
          text: "This is the network's own currency.",
          isFailure: true,
        })
      else if (result.kind === 'notToken')
        setNamedOutcome({
          text: 'This address is not a token.',
          isFailure: true,
        })
      else if (result.kind === 'none' || usable(result.balance) <= 0n)
        setNamedOutcome({
          text: `This contract holds no ${result.symbol}.`,
          isFailure: true,
        })
      else {
        dispatch(
          tokensActions.loadMetadata({
            chainId,
            address: checksummed,
            symbol: result.symbol,
            decimals: result.decimals,
          }),
        )
        take({ [checksummed]: usable(result.balance) })
        setNamedOutcome({ text: `${result.symbol} added to the balances.` })
        setNamed('')
      }
    } catch (error) {
      captureException(error)
      setNamedOutcome({
        text: 'The token could not be read. Try again.',
        isFailure: true,
      })
    } finally {
      setIsLookingUp(false)
    }
  }

  const searchButton = useRef<HTMLButtonElement>(null)
  // The button can take the focus once there is something to search.
  const isReady = candidates !== undefined
  useEffect(() => {
    if (isReady) searchButton.current?.focus()
  }, [isReady])
  const addedTokens = Object.keys(added)

  return (
    <Modal
      onClose={onClose}
      initialFocus={
        searchButton as unknown as React.MutableRefObject<HTMLInputElement | null>
      }
    >
      <div className="flex min-h-screen items-center justify-center">
        <Dialog.Overlay className="fixed inset-0 z-40" />
        <div className="z-50 mx-2 w-full max-w-sm space-y-6 rounded-lg border border-gray-200 bg-white p-4 md:mx-auto md:p-5 dark:border-white/10 dark:bg-black">
          <div className="space-y-2">
            <Dialog.Title className="flex items-center justify-between text-sm font-medium">
              <div>Add missing tokens</div>
              <button
                onClick={onClose}
                className="opacity-50 transition hover:opacity-100 focus:outline-none"
              >
                <XMarkIcon className="size-5" />
              </button>
            </Dialog.Title>
            <div className={NOTE}>
              Tokens sent to this contract directly may not be listed. They can
              be found here.
            </div>
          </div>

          <div className="space-y-3">
            <div className={SECTION_TITLE}>Search known tokens</div>
            {!hasPrices ? (
              <div className={NOTE}>Not available on test networks.</div>
            ) : progress ? (
              <div className="space-y-2">
                <div className="h-1.5 overflow-hidden rounded-full bg-gray-200 dark:bg-gray-700">
                  <div
                    className="h-full rounded-full bg-gray-900 transition-all dark:bg-gray-300"
                    style={{
                      width: `${(100 * progress.checked) / (progress.total || 1)}%`,
                    }}
                  />
                </div>
                <div className="flex items-center justify-between gap-2">
                  <div className={NOTE}>
                    Checked {progress.checked.toLocaleString()} of{' '}
                    {progress.total.toLocaleString()}
                  </div>
                  <Button
                    size="xs"
                    variant="secondary"
                    onClick={() => {
                      controller.current?.abort()
                      setProgress(undefined)
                    }}
                  >
                    Cancel
                  </Button>
                </div>
              </div>
            ) : (
              <div className="space-y-3">
                <div className={NOTE}>
                  {candidates === undefined
                    ? 'Loading...'
                    : `Checks this contract for balances of the ${count(toSearch.length)} with a known price on ${network} that it does not show yet.`}
                </div>
                <div className="flex items-center justify-between gap-2">
                  <div className={outcome?.isFailure ? FAILURE : NOTE}>
                    {outcome?.text}
                  </div>
                  <div className="flex shrink-0 items-center gap-2">
                    {unread.length > 0 && (
                      <Button
                        size="xs"
                        variant="secondary"
                        onClick={() => search(unread)}
                      >
                        Try again
                      </Button>
                    )}
                    <Button
                      ref={searchButton}
                      size="xs"
                      isDisabled={toSearch.length === 0}
                      onClick={() => search(toSearch)}
                    >
                      Search
                    </Button>
                  </div>
                </div>
              </div>
            )}
          </div>

          <div className="space-y-3">
            <div className={SECTION_TITLE}>Add by address</div>
            <div className="flex items-center gap-2">
              <input
                value={named}
                placeholder="Token contract address (0x…)"
                spellCheck={false}
                autoComplete="off"
                onChange={(event) => {
                  setNamed(event.target.value)
                  setNamedOutcome(undefined)
                }}
                onKeyDown={(event) => {
                  if (event.key === 'Enter') addNamed()
                }}
                className="w-full min-w-0 rounded border border-gray-200 bg-transparent px-3 py-2 font-mono text-xs transition focus:outline-none focus:ring-2 dark:border-gray-700"
              />
              <Button
                size="xs"
                isLoading={isLookingUp}
                isDisabled={!isWellFormed || isLookingUp}
                onClick={addNamed}
              >
                Add
              </Button>
            </div>
            {typed !== '' && !isWellFormed ? (
              <div className={NOTE}>
                An address is 0x followed by 40 characters.
              </div>
            ) : (
              namedOutcome && (
                <div className={namedOutcome.isFailure ? FAILURE : NOTE}>
                  {namedOutcome.text}
                </div>
              )
            )}
          </div>

          {addedTokens.length > 0 && (
            <div className="space-y-1">
              <div className={SECTION_TITLE}>Added</div>
              <div className="no-scrollbar max-h-48 divide-y divide-gray-100 overflow-y-scroll dark:divide-white/10">
                {addedTokens.map((token) => (
                  <AddedRow
                    key={token}
                    account={account}
                    token={token}
                    amount={added[token]}
                  />
                ))}
              </div>
            </div>
          )}

          <div className="flex justify-end">
            <Button size="xs" variant="secondary" onClick={onClose}>
              Done
            </Button>
          </div>
        </div>
      </div>
    </Modal>
  )
}

// Finds balances a contract holds in tokens its page does not list: every
// token of the chain that has a price is asked about when the visitor
// starts the search, and one token can be named by its address. What is
// found shows with the other balances for this visit and is reported to
// the indexer, which checks it and lists it for everybody.
const AddMissingTokens = ({ account }: { account: Contract }): JSX.Element => {
  const [isOpen, setIsOpen] = useState(false)
  const [added, setAdded] = useState<IBalance>({})

  return (
    <>
      <Button
        variant="tertiary"
        // Narrower than the app's buttons are by default: it shares the
        // row of a card's title with that card's action.
        className="px-2"
        prefix={<PlusIcon />}
        onClick={() => setIsOpen(true)}
      >
        Add missing tokens
      </Button>
      {isOpen && (
        <MissingTokensModal
          account={account}
          added={added}
          onAdded={(found) => setAdded((before) => ({ ...before, ...found }))}
          onClose={() => setIsOpen(false)}
        />
      )}
    </>
  )
}

// The header of a balances section for a contract that shows no balance,
// so that a token it holds can still be added.
export const NoBalances = ({ account }: { account: Contract }): JSX.Element => (
  <ChildSegment
    title="Balances"
    titleButton={<AddMissingTokens account={account} />}
    body={<></>}
  />
)

export default AddMissingTokens
