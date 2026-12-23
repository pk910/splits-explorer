import React, { useEffect, useRef, useState } from 'react'

import { isAddress } from 'viem'

import Input from '~/components/inputs/Input'
import Button from '~/components/ui/button'
import { reportTokens } from '~/data/hint'
import { PRICE_MAX_AGE_SECONDS, loadPriceEntries } from '~/data/prices'
import {
  ScanClient,
  ScanProgress,
  lookUpToken,
  scanBalances,
} from '~/data/tokenScan'
import { useAppDispatch } from '~/hooks/redux'
import { splitsActions } from '~/store/splitsSlice'
import { tokensActions } from '~/store/tokensSlice'
import { IAccountType, IAddress, IBalance, IUser } from '~/types'
import { isTestnet } from '~/utils'
import { getLoadedAccountTokensList } from '~/utils/account'
import { getAddress } from '~/utils/addresses'
import { captureException } from '~/utils/errors'
import { getReadPublicClient } from '~/utils/requests'
import { isSplit } from '~/utils/splits'
import { cn } from '~/utils/tailwind-utils'

const ZERO_ADDRESS = `0x${'0'.repeat(40)}`

const count = (n: number): string =>
  `${n.toLocaleString()} ${n === 1 ? 'token' : 'tokens'}`

type Outcome = { text: string; isFailure?: boolean }

// Finds balances a contract holds in tokens its page does not list: by
// asking about every token of the chain that has a price, when the visitor
// asks for that, and for one token the visitor names by its address. What
// is found shows with the other balances for this visit and is reported
// to the indexer, which checks it and lists it for everybody.
const TokenCheck = ({
  account,
}: {
  account: Exclude<IAccountType, IUser>
}): JSX.Element => {
  const { address, chainId } = account
  const dispatch = useAppDispatch()

  const [progress, setProgress] = useState<ScanProgress>()
  const [isPreparing, setIsPreparing] = useState(false)
  const [outcome, setOutcome] = useState<Outcome>()
  const controller = useRef<AbortController>()
  useEffect(() => () => controller.current?.abort(), [])

  const [named, setNamed] = useState('')
  const [isLookingUp, setIsLookingUp] = useState(false)
  const [namedOutcome, setNamedOutcome] = useState<Outcome>()

  // A split keeps one unit of every token back; the rest can be
  // distributed.
  const usable = (balance: bigint): bigint =>
    isSplit(account) ? balance - 1n : balance

  // Shows the balances with the others and reports the tokens the store
  // does not name for the contract.
  const take = (found: IBalance) => {
    const tokens = Object.keys(found)
    if (tokens.length === 0) return
    // What the store names for the contract apart from its balances: a
    // balance on the page may come from the app's own list of tokens.
    const named = new Set(
      getLoadedAccountTokensList({ ...account, balances: {} }).map((token) =>
        token.toLowerCase(),
      ),
    )
    dispatch(
      splitsActions.addFoundBalances({ chainId, address, balances: found }),
    )
    reportTokens(
      chainId,
      address,
      tokens.filter((token) => !named.has(token.toLowerCase())),
    )
  }

  const isRunning = isPreparing || progress !== undefined

  const check = async () => {
    if (isRunning) return
    const run = new AbortController()
    controller.current = run
    setOutcome(undefined)
    setIsPreparing(true)
    try {
      const listed = await loadPriceEntries(chainId)
      const now = Date.now() / 1000
      const shown = new Set(
        Object.keys(account.balances).map((token) => token.toLowerCase()),
      )
      const tokens = (listed?.prices ?? [])
        .filter(
          ({ token, time }) =>
            token !== ZERO_ADDRESS &&
            !shown.has(token) &&
            now - time <= PRICE_MAX_AGE_SECONDS,
        )
        .map(({ token }) => getAddress(token) as IAddress)
      setIsPreparing(false)
      const result = await scanBalances(
        getReadPublicClient(chainId) as unknown as ScanClient,
        address,
        tokens,
        { signal: run.signal, onProgress: setProgress },
      )
      const found = Object.fromEntries(
        Object.entries(result.found)
          .map(([token, balance]) => [token, usable(balance)] as const)
          .filter(([, balance]) => balance > 0n),
      )
      take(found)
      const foundCount = Object.keys(found).length
      const foundText =
        foundCount > 0
          ? `Found ${foundCount.toLocaleString()} more ${foundCount === 1 ? 'token' : 'tokens'}.`
          : 'No further tokens found.'
      if (result.wasCancelled)
        setOutcome({
          text: `Stopped after ${result.checked.toLocaleString()} of ${count(result.total)}. ${foundCount > 0 ? foundText : ''}`,
        })
      else if (result.failed > 0)
        setOutcome({
          text: `The check could not be completed: ${count(result.failed)} of ${result.total.toLocaleString()} could not be read. ${foundCount > 0 ? foundText : ''}`,
          isFailure: true,
        })
      else setOutcome({ text: foundText })
    } catch (error) {
      captureException(error)
      setOutcome({
        text: 'The check could not be started: the list of tokens could not be loaded.',
        isFailure: true,
      })
    } finally {
      setIsPreparing(false)
      setProgress(undefined)
    }
  }

  const addNamed = async () => {
    const token = named.trim()
    if (isLookingUp) return
    if (!isAddress(token)) {
      setNamedOutcome({ text: 'This is not an address.', isFailure: true })
      return
    }
    setIsLookingUp(true)
    setNamedOutcome(undefined)
    try {
      const checksummed = getAddress(token) as IAddress
      const result = await lookUpToken(
        getReadPublicClient(chainId) as unknown as ScanClient,
        address,
        checksummed,
      )
      if (result.kind === 'notToken')
        setNamedOutcome({
          text: 'This address is not a token.',
          isFailure: true,
        })
      else if (result.kind === 'none' || usable(result.balance) <= 0n)
        setNamedOutcome({
          text: `This contract holds no ${result.symbol}.`,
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
        setNamedOutcome({ text: `${result.symbol} added.` })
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

  const note = (shown: Outcome | undefined) =>
    shown && (
      <div
        className={cn(
          'text-xs/5 text-gray-500 dark:text-gray-400',
          shown.isFailure && 'text-red-500 dark:text-red-400',
        )}
      >
        {shown.text}
      </div>
    )

  return (
    <div className="space-y-3 text-sm">
      {/* Only tokens with a price are worth asking about, and testnets
          have no prices. */}
      {!isTestnet(chainId) && (
        <div className="space-y-2">
          <div className="flex items-center justify-between gap-2">
            <div className="text-xs/5 text-gray-500 dark:text-gray-400">
              {progress
                ? `Checked ${progress.checked.toLocaleString()} of ${count(progress.total)}`
                : 'Tokens sent here directly may not be listed.'}
            </div>
            {progress ? (
              <Button
                size="xs"
                variant="secondary"
                onClick={() => controller.current?.abort()}
              >
                Cancel
              </Button>
            ) : (
              <Button
                size="xs"
                variant="secondary"
                isLoading={isPreparing}
                isDisabled={isPreparing}
                onClick={check}
              >
                Check for more tokens
              </Button>
            )}
          </div>
          {progress && (
            <div className="h-1.5 overflow-hidden rounded-full bg-gray-200 dark:bg-gray-700">
              <div
                className="h-full rounded-full bg-gray-900 transition-all dark:bg-gray-300"
                style={{
                  width: `${(100 * progress.checked) / (progress.total || 1)}%`,
                }}
              />
            </div>
          )}
          {note(outcome)}
        </div>
      )}
      <div className="space-y-2">
        <div className="flex items-center gap-2">
          <Input
            placeholder="Add a token by address"
            value={named}
            onChange={(event) => {
              setNamed(event.target.value)
              setNamedOutcome(undefined)
            }}
            onKeyDown={(event) => {
              if (event.key === 'Enter') addNamed()
            }}
          />
          <Button
            size="xs"
            variant="secondary"
            isLoading={isLookingUp}
            isDisabled={isLookingUp || named.trim() === ''}
            onClick={addNamed}
          >
            Add
          </Button>
        </div>
        {note(namedOutcome)}
      </div>
    </div>
  )
}

export default TokenCheck
