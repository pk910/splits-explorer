import React, { useEffect, useState } from 'react'

import ChainLogo from '~/components/ChainLogo'
import SplitsToggle from '~/components/SplitsToggle'
import Button from '~/components/ui/button'
import { Dialog, SplitsDialogContent } from '~/components/ui/dialog'
import { SupportedChainId } from '~/constants/chains'
import { useAppSelector } from '~/hooks/redux'
import {
  WithdrawConfigState,
  useSetWithdrawConfig,
  useWarehouseChains,
  useWithdrawConfigs,
} from '~/hooks/useWithdrawConfig'
import { useLoadConnectedAccounts } from '~/hooks/utils'
import { selectTestnetMode } from '~/store/settingsSlice'
import { selectWeb3ConnectedAddress } from '~/store/splitsSlice'
import { IAddress } from '~/types'
import { getAllChainIds } from '~/utils'
import { cn } from '~/utils/tailwind-utils'
import {
  MAX_INCENTIVE_PERCENT,
  describeWithdrawConfig,
} from '~/utils/withdrawConfig'

const NOTE = 'text-xs/5 text-gray-500 dark:text-gray-400'

// "allowed", "blocked", or that it could not be read, with a way to read
// it again. Never "allowed" for a read that failed.
const StateText = ({ state }: { state: WithdrawConfigState }): JSX.Element =>
  state.config ? (
    <span
      className={cn(
        state.config.isBlockedForOthers && 'text-black dark:text-white',
      )}
    >
      {describeWithdrawConfig(state.config)}
    </span>
  ) : state.hasFailed ? (
    <span>
      unknown ·{' '}
      <button
        className="underline underline-offset-2 focus:outline-none"
        onClick={(event) => {
          event.stopPropagation()
          state.retry()
        }}
      >
        retry
      </button>
    </span>
  ) : (
    <span>…</span>
  )

// Whether others can trigger withdrawals for the address from the
// warehouse, per chain on which that matters for it, and for the address's
// own wallet the way to change it. Shows nothing where it matters on no
// chain.
export const WithdrawProtectionStatus = ({
  address,
  chainIds,
  className,
}: {
  address: IAddress
  // The chains to show; by default those on which the setting matters for
  // the address.
  chainIds?: SupportedChainId[]
  className?: string
}): JSX.Element | null => {
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)
  const isOwn =
    !!connectedAddress &&
    connectedAddress.toLowerCase() === address.toLowerCase()
  // The chains on which the setting matters are found in the wallet's files.
  useLoadConnectedAccounts(isOwn && !chainIds)
  const matter = useWarehouseChains(address)
  const shown = chainIds ?? matter
  const states = useWithdrawConfigs(address, shown)
  const [isSettingsOpen, setIsSettingsOpen] = useState(false)

  if (shown.length === 0) return null
  return (
    <div className={cn('space-y-1', NOTE, className)}>
      {states.map((state) => (
        <div key={state.chainId} className="flex items-center gap-1.5">
          {shown.length > 1 && <ChainLogo chainId={state.chainId} size="xs" />}
          <span>
            Withdrawals by others: <StateText state={state} />
          </span>
        </div>
      ))}
      {isOwn && (
        <>
          <button
            className="underline underline-offset-2 focus:outline-none"
            onClick={(event) => {
              event.stopPropagation()
              setIsSettingsOpen(true)
            }}
          >
            Withdraw settings
          </button>
          <WithdrawSettingsDialog
            address={address}
            chainIds={shown}
            isOpen={isSettingsOpen}
            setIsOpen={setIsSettingsOpen}
          />
        </>
      )}
    </div>
  )
}

// One chain of the settings: its state, the switch, and the share for
// others behind "Advanced".
const SettingsRow = ({
  state,
  isBusy,
  isOtherBusy,
  onChange,
}: {
  state: WithdrawConfigState
  // A change on this chain is under way; one on another chain is.
  isBusy: boolean
  isOtherBusy: boolean
  onChange: (isBlockedForOthers: boolean, incentivePercent: number) => void
}): JSX.Element => {
  const { config } = state
  const [isAdvancedOpen, setIsAdvancedOpen] = useState(false)
  const [percent, setPercent] = useState('')
  // The field follows what the chain says.
  useEffect(() => {
    if (config) setPercent(String(config.incentivePercent))
  }, [config])

  const typed = Number(percent)
  const isValid =
    percent.trim() !== '' &&
    Number.isFinite(typed) &&
    typed >= 0 &&
    typed <= MAX_INCENTIVE_PERCENT
  const isDisabled = !config || isBusy || isOtherBusy

  return (
    <div className="space-y-2 py-3">
      <div className="flex items-center justify-between gap-3">
        <div className="min-w-0 space-y-0.5">
          <ChainLogo withLabel chainId={state.chainId} />
          <div className={NOTE}>
            Withdrawals by others: <StateText state={state} />
          </div>
        </div>
        <label
          className={cn(
            'flex shrink-0 items-center gap-2 text-xs',
            isDisabled && 'opacity-50',
          )}
        >
          <span>{isBusy ? 'Changing…' : 'Only I can withdraw'}</span>
          <SplitsToggle
            isEnabled={config?.isBlockedForOthers ?? false}
            disabled={isDisabled}
            setValue={(enabled) =>
              config && onChange(enabled, config.incentivePercent)
            }
          />
        </label>
      </div>
      <button
        className={cn(NOTE, 'underline underline-offset-2 focus:outline-none')}
        onClick={() => setIsAdvancedOpen(!isAdvancedOpen)}
      >
        Advanced
      </button>
      {isAdvancedOpen && (
        <div className="space-y-2">
          <div className={NOTE}>
            {config?.isBlockedForOthers
              ? 'Nobody else can withdraw for you here, so there is nobody to reward.'
              : 'A share of each withdrawn amount that somebody else may keep for withdrawing your balances to you. 0 means they do it for nothing.'}
          </div>
          <div className="flex items-center gap-2">
            <input
              type="number"
              min={0}
              max={MAX_INCENTIVE_PERCENT}
              step={0.01}
              value={percent}
              disabled={isDisabled || !!config?.isBlockedForOthers}
              onChange={(event) => setPercent(event.target.value)}
              className="w-24 rounded border border-gray-200 bg-transparent px-3 py-2 text-sm transition focus:outline-none focus:ring-2 disabled:opacity-50 dark:border-gray-700"
            />
            <span className="text-sm">%</span>
            <Button
              size="xs"
              variant="secondary"
              isDisabled={
                isDisabled ||
                !!config?.isBlockedForOthers ||
                !isValid ||
                typed === config?.incentivePercent
              }
              onClick={() =>
                config && onChange(config.isBlockedForOthers, typed)
              }
            >
              Save
            </Button>
          </div>
          {!isValid && percent.trim() !== '' && (
            <div className="text-xs/5 text-red-500 dark:text-red-400">
              Between 0 and {MAX_INCENTIVE_PERCENT} %.
            </div>
          )}
        </div>
      )}
    </div>
  )
}

// Where the connected wallet says who may withdraw its balances from the
// warehouse, chain by chain.
export const WithdrawSettingsDialog = ({
  address,
  chainIds,
  isOpen,
  setIsOpen,
}: {
  address: IAddress
  // The chains listed first; without any, every chain is listed.
  chainIds: SupportedChainId[]
  isOpen: boolean
  setIsOpen: (isOpen: boolean) => void
}): JSX.Element => {
  const testnetMode = useAppSelector(selectTestnetMode)
  const [isShowingAll, setIsShowingAll] = useState(false)
  const all = getAllChainIds(testnetMode)
  const listed = isShowingAll || chainIds.length === 0 ? all : chainIds
  // Nothing is read before the dialog is open.
  const states = useWithdrawConfigs(isOpen ? address : undefined, listed)
  const { setWithdrawConfig, pendingChainId } = useSetWithdrawConfig()

  return (
    <Dialog open={isOpen} onOpenChange={setIsOpen}>
      {isOpen && (
        <SplitsDialogContent id="withdrawSettings" title="Withdraw settings">
          <>
            <div className="text-sm">
              By default anyone can trigger a withdrawal of your balances to
              your own address. You can block that here; you can always withdraw
              yourself.
            </div>
            <div className="divide-y divide-gray-200 dark:divide-gray-700">
              {states.map((state) => (
                <SettingsRow
                  key={state.chainId}
                  state={state}
                  isBusy={pendingChainId === state.chainId}
                  isOtherBusy={
                    pendingChainId !== undefined &&
                    pendingChainId !== state.chainId
                  }
                  onChange={(isBlockedForOthers, incentivePercent) =>
                    setWithdrawConfig(state.chainId, {
                      isBlockedForOthers,
                      // Blocked for others leaves nobody to reward.
                      incentivePercent: isBlockedForOthers
                        ? 0
                        : incentivePercent,
                    })
                  }
                />
              ))}
            </div>
            {listed.length < all.length && (
              <button
                className={cn(
                  NOTE,
                  'underline underline-offset-2 focus:outline-none',
                )}
                onClick={() => setIsShowingAll(true)}
              >
                Show all networks
              </button>
            )}
            <div className={NOTE}>
              Balances in splits of the first version cannot be protected this
              way: anyone can withdraw them to their owner.
            </div>
          </>
        </SplitsDialogContent>
      )}
    </Dialog>
  )
}
