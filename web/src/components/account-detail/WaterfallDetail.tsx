import React, { useEffect, useState } from 'react'

import { Transition } from '@headlessui/react'
import { ChevronDownIcon } from '@heroicons/react/20/solid'

import AddressLink from '~/components/AddressLink'
import SplitsAvatar from '~/components/SplitsAvatar'
import StatusPill from '~/components/StatusPill'
import AccountHeader from '~/components/account-detail/AccountHeader'
import AddMissingTokens from '~/components/account-detail/AddMissingTokens'
import ContractDetailContainer from '~/components/account-detail/ContractDetailContainer'
import SplitRecipients from '~/components/account-detail/SplitRecipients'
import WaterfallEarnings from '~/components/account-detail/account-earnings/WaterfallEarnings'
import AccountHistory from '~/components/account-detail/account-history/AccountHistory'
import TwoColumnLayout from '~/components/page-layouts/TwoColumnLayout'
import { SupportedChainId } from '~/constants/chains'
import { ZERO } from '~/constants/splits'
import { loadAccount } from '~/data'
import { useAppDispatch, useAppSelector } from '~/hooks/redux'
import { useTokenMetadata } from '~/hooks/useTokens'
import { selectAccount, splitsActions } from '~/store/splitsSlice'
import { IAccount, IWaterfallModule, IWaterfallTranche } from '~/types'
import { validateSplit } from '~/utils/account'
import { displayBigNumber } from '~/utils/display'
import { captureException } from '~/utils/errors'
import { getPercentFromBigNumbers } from '~/utils/numbers'
import { isSplitType } from '~/utils/splits'
import { getWaterfallTotals } from '~/utils/waterfall'

const WaterfallDetail = ({ account }: { account: IAccount }): JSX.Element => {
  const { address, chainId } = account
  const waterfallModule = useAppSelector((state) =>
    selectAccount(state, address, chainId),
  )
  if (waterfallModule?.type !== 'waterfall')
    throw new Error(`Wrong detail page for waterfall: ${address}`)

  return (
    <TwoColumnLayout
      header={<AccountHeader account={account} />}
      leftColumn={
        <>
          <ContractDetailContainer
            account={account}
            contractTabTitle={'Waterfall'}
            contractBody={
              <div className="space-y-2">
                <WaterfallDisplay
                  waterfallModule={waterfallModule}
                  chainId={chainId}
                />
              </div>
            }
          />
          <AccountHistory account={account} />
        </>
      }
      rightColumn={
        <div className="space-y-4">
          <WaterfallEarnings waterfallModule={waterfallModule} />
          <div className="flex justify-end">
            <AddMissingTokens account={waterfallModule} />
          </div>
        </div>
      }
    />
  )
}

const WaterfallDisplay = ({
  waterfallModule,
  chainId,
}: {
  waterfallModule: IWaterfallModule
  chainId: SupportedChainId
}): JSX.Element => {
  const { funded: totalWaterfallFunding } = getWaterfallTotals(waterfallModule)

  return (
    <div className={'py-2'}>
      {waterfallModule.tranches.map((tranche, index) => (
        <WaterfallTrancheContainer
          key={`tranche-${index}`}
          trancheIndex={index}
          chainId={chainId}
          waterfallToken={waterfallModule.token}
          waterfallTranche={tranche}
          isResidual={index === waterfallModule.tranches.length - 1}
          isTrancheComplete={
            tranche.size
              ? totalWaterfallFunding >= tranche.startAmount + tranche.size
              : false
          }
          isTrancheActive={
            totalWaterfallFunding >= tranche.startAmount
              ? tranche.size
                ? totalWaterfallFunding < tranche.startAmount + tranche.size
                : true
              : false
          }
        />
      ))}
    </div>
  )
}

const WaterfallTrancheContainer = ({
  trancheIndex,
  waterfallToken,
  chainId,
  waterfallTranche,
  isResidual,
  isTrancheComplete,
  isTrancheActive,
}: {
  waterfallToken: string
  chainId: SupportedChainId
  trancheIndex: number
  waterfallTranche: IWaterfallTranche
  isResidual: boolean
  isTrancheComplete: boolean
  isTrancheActive: boolean
}): JSX.Element => {
  return (
    <div className="flex space-x-4">
      <div className="flex flex-col items-center">
        <div className="flex h-6 w-6 flex-shrink-0 items-center justify-center rounded-full border border-gray-200 text-xs dark:border-white/20">
          {trancheIndex + 1}
        </div>
        {!isResidual && (
          <div className="w-px flex-grow bg-gray-200 dark:bg-white/20" />
        )}
      </div>
      <div className="w-full space-y-3 pb-8">
        <div className="flex items-center justify-between">
          <div className="flex items-center space-x-2 pt-0.5">
            <div className="text-xs">
              {isResidual ? 'Residual tranche' : `Tranche ${trancheIndex + 1}`}
            </div>
            {isTrancheComplete ? (
              <StatusPill variant="complete" />
            ) : isTrancheActive ? (
              <StatusPill variant="active" />
            ) : undefined}
          </div>
        </div>
        <WaterfallTrancheDisplay
          token={waterfallToken}
          chainId={chainId}
          tranche={waterfallTranche}
          includeProgressBar={!isResidual}
        />
      </div>
    </div>
  )
}

const WaterfallTrancheDisplay = ({
  token,
  chainId,
  tranche,
  includeProgressBar,
}: {
  token: string
  chainId: SupportedChainId
  tranche: IWaterfallTranche
  includeProgressBar: boolean
}): JSX.Element => {
  // A tranche's recipient can be a split. Its recipients are shown with
  // the tranche, so the split is read with the page.
  const [isExpanded, setIsExpanded] = useState(true)
  const isRecipientSplit = isSplitType(tranche.recipientType ?? undefined)
  const dispatch = useAppDispatch()
  const split = validateSplit(
    useAppSelector((state) => selectAccount(state, tranche.recipient, chainId)),
  )
  const isSplitLoaded = !!split && !split.isHeadOnly
  useEffect(() => {
    if (!isRecipientSplit || isSplitLoaded) return
    loadAccount(tranche.recipient, chainId)
      .then((loaded) => {
        if (loaded) dispatch(splitsActions.loadAccounts([loaded]))
      })
      .catch(captureException)
  }, [chainId, dispatch, isRecipientSplit, isSplitLoaded, tranche.recipient])

  const toggleExpanded = () => setIsExpanded(!isExpanded)
  const tokenMetadata = useTokenMetadata(token)

  return (
    <div className="rounded border border-black/10 p-4 shadow-sm dark:border-white/10">
      <div className={'flex justify-between'}>
        <div className="flex items-center space-x-1.5">
          <SplitsAvatar
            address={tranche.recipient}
            size={20}
            fallbackType={tranche.recipientType ?? undefined}
          />
          <AddressLink
            address={tranche.recipient}
            chainId={chainId}
            shouldUseDisplayName={true}
            linkCss={'text-xs'}
          />
          {isRecipientSplit && (
            <button
              className={`${
                isExpanded
                  ? `text-black dark:text-white`
                  : `text-gray-400 hover:text-black dark:text-gray-500 dark:hover:text-white`
              } pl-0.5 transition focus:outline-none`}
              onClick={toggleExpanded}
            >
              <ChevronDownIcon
                className={`h-4 w-4 ${
                  isExpanded ? `rotate-0` : `-rotate-90`
                } transition`}
              />
            </button>
          )}
        </div>
        {includeProgressBar && tranche.size && (
          <div className="text-xs text-gray-400 dark:text-gray-500">
            {parseFloat(
              getPercentFromBigNumbers(
                tranche.fundedAmount,
                tranche.size,
                1,
              ).toFixed(1),
            )}
            % paid
          </div>
        )}
      </div>
      {includeProgressBar && (
        <WaterfallProgressBar
          waterfallTranche={tranche}
          symbol={tokenMetadata?.symbol}
          decimals={tokenMetadata?.decimals ?? 18}
        />
      )}
      {isExpanded && split && (
        <div className="mt-2">
          <SplitRecipients
            id={split.address}
            chainId={chainId}
            recipients={split.recipients}
            displayMenu={false}
          />
        </div>
      )}
    </div>
  )
}

const WaterfallProgressBar = ({
  waterfallTranche,
  symbol,
  decimals,
}: {
  waterfallTranche: IWaterfallTranche
  symbol?: string
  decimals: number
}): JSX.Element => {
  const trancheSizeClaimedPercent = waterfallTranche.size
    ? getPercentFromBigNumbers(
        waterfallTranche.claimedAmount,
        waterfallTranche.size,
        0,
      )
    : waterfallTranche.fundedAmount > ZERO
      ? getPercentFromBigNumbers(
          waterfallTranche.claimedAmount,
          waterfallTranche.fundedAmount,
          0,
        )
      : 0
  const activeBalance =
    waterfallTranche.fundedAmount - waterfallTranche.claimedAmount
  const trancheSizeFundedPercent = waterfallTranche.size
    ? getPercentFromBigNumbers(activeBalance, waterfallTranche.size, 0)
    : waterfallTranche.fundedAmount > ZERO
      ? getPercentFromBigNumbers(
          activeBalance,
          waterfallTranche.fundedAmount,
          0,
        )
      : 0

  const [active, setActive] = useState<boolean>(false)
  const showTip = () => {
    setActive(true)
  }
  const hideTip = () => {
    setActive(false)
  }

  return (
    <div onMouseEnter={showTip} onMouseLeave={hideTip}>
      <div className="relative mt-3 flex h-2.5 flex-grow items-stretch">
        <div
          className={`absolute flex h-full w-full overflow-hidden bg-gray-200 dark:bg-gray-700 ${
            waterfallTranche.size ? `rounded-full` : `rounded-l-full`
          }`}
        >
          <div
            className="h-full bg-green-400 dark:bg-green-600"
            style={{ width: `${trancheSizeClaimedPercent}%` }}
          />
          <div
            className="h-full bg-blue-400 dark:bg-blue-600"
            style={{ width: `${trancheSizeFundedPercent}%` }}
          />
        </div>
        <div className="relative flex w-full flex-col items-center">
          <Transition
            show={active}
            enter="transition-all duration-150"
            enterFrom="opacity-0 scale-90"
            enterTo="opacity-100 scale-100"
            leave="transition-all duration-150"
            leaveFrom="opacity-100 scale-100"
            leaveTo="opacity-0 scale-90"
            className={`absolute bottom-full z-50 mb-1 transform whitespace-nowrap rounded bg-black bg-opacity-90 px-2 py-1.5 text-xs text-white shadow-md transition dark:bg-white dark:text-black`}
          >
            <div className="space-y-1.5 text-xs">
              {waterfallTranche.size && (
                <WaterfallGraphTooltipItem
                  color={'bg-gray-200 dark:bg-gray-700'}
                  label={'Unfunded'}
                  value={waterfallTranche.size - waterfallTranche.fundedAmount}
                  symbol={symbol}
                  decimals={decimals}
                />
              )}
              <WaterfallGraphTooltipItem
                color={'bg-blue-400 dark:bg-blue-600'}
                label={'Balance'}
                value={
                  waterfallTranche.fundedAmount - waterfallTranche.claimedAmount
                }
                symbol={symbol}
                decimals={decimals}
              />
              <WaterfallGraphTooltipItem
                color={'bg-green-400 dark:bg-green-600'}
                label={'Distributed'}
                value={waterfallTranche.claimedAmount}
                symbol={symbol}
                decimals={decimals}
              />
              <div className="h-px w-full bg-gray-600 dark:bg-gray-400" />
              <WaterfallGraphTooltipItem
                label={'Tranche Size'}
                value={waterfallTranche.size ?? waterfallTranche.fundedAmount}
                symbol={symbol}
                decimals={decimals}
              />
            </div>
          </Transition>
        </div>
      </div>
      <div className="mt-1.5 flex items-center justify-between text-xs">
        <div className="flex items-center space-x-2">
          {waterfallTranche.claimedAmount > ZERO && (
            <WaterfallGraphTooltipItem
              color={'bg-green-400 dark:bg-green-600'}
              label={'Distributed'}
              symbol={symbol}
            />
          )}
          {waterfallTranche.fundedAmount - waterfallTranche.claimedAmount >
            ZERO && (
            <WaterfallGraphTooltipItem
              color={'bg-blue-400 dark:bg-blue-600'}
              label={'Balance'}
              symbol={symbol}
            />
          )}
          {waterfallTranche.size &&
            waterfallTranche.size - waterfallTranche.fundedAmount > ZERO && (
              <WaterfallGraphTooltipItem
                color={'bg-gray-200 dark:bg-gray-700'}
                label={'Unfunded'}
                symbol={symbol}
              />
            )}
        </div>
        <div>
          {displayBigNumber({
            amount: waterfallTranche.size ?? waterfallTranche.fundedAmount,
            tokenDecimals: decimals,
          })}{' '}
          {symbol}
        </div>
      </div>
    </div>
  )
}

const WaterfallGraphTooltipItem = ({
  color,
  label,
  value,
  symbol,
  decimals,
}: {
  color?: string
  label: string
  value?: bigint
  symbol?: string
  decimals?: number
}) => {
  return (
    <div className="flex items-center space-x-1.5">
      {color && <div className={`h-2 w-2 rounded-full ${color}`} />}
      <div>{label}</div>
      {value && symbol && (
        <div className="font-tabular flex-grow pl-4 text-right">
          {displayBigNumber({ amount: value, tokenDecimals: decimals })}{' '}
          {symbol}
        </div>
      )}
    </div>
  )
}

export default WaterfallDetail
