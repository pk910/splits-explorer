import React, { useEffect, useState } from 'react'

import {
  BanknotesIcon,
  ChartBarIcon,
  ArrowDownTrayIcon,
  PencilSquareIcon,
  PlusSmallIcon,
  UserPlusIcon,
  UserMinusIcon,
  UsersIcon,
} from '@heroicons/react/20/solid'
import { CSVLink } from 'react-csv'

import AddressLink from '~/components/AddressLink'
import LoadingSpinner from '~/components/LoadingSpinner'
import SplitsAvatar from '~/components/SplitsAvatar'
import Token from '~/components/Token'
import {
  HistoryEventDistributionSubrow,
  HistoryRowItem,
  HistoryRowSubItem,
} from '~/components/account-detail/account-history/HistoryItem'
import {
  HistoryEventCreateLiquidSplit,
  HistoryEventTransferLiquidSplitNFT,
  HistoryEventReceivedLiquidSplitNFT,
  HistoryEventRemovedLiquidSplitNFT,
} from '~/components/account-detail/account-history/LiquidSplit'
import {
  HistoryEventCreatePassThroughWallet,
  HistoryEventOwnerSwapDiversifierFunds,
  HistoryEventPassThroughFunds,
  HistoryEventReceiveOwnerSwappedDiversifierFunds,
  HistoryEventReceivePassThroughFunds,
  HistoryEventUpdatePassThroughAccount,
} from '~/components/account-detail/account-history/PassThroughWallet'
import {
  HistoryEventControlTransfer,
  HistoryEventFromUserControlTransfer,
  HistoryEventToUserControlTransfer,
} from '~/components/account-detail/account-history/SplitControlTransfer'
import {
  HistoryEventCreateSwapper,
  HistoryEventReceiveSwappedFunds,
  HistoryEventSwapFunds,
  HistoryEventSwapperBeneficiaryAdded,
  HistoryEventSwapperBeneficiaryRemoved,
  HistoryEventUpdateSwapperBeneficiary,
  HistoryEventUpdateSwapperToken,
} from '~/components/account-detail/account-history/Swapper'
import {
  HistoryEventWaterfallDistributed,
  HistoryEventReceivedWaterfallDistribution,
  HistoryEventRecoverNonWaterfallFunds,
  HistoryEventReceivedNonWaterfallFunds,
  HistoryEventCreateWaterfall,
  HistoryEventWaterfallRecipientAdded,
} from '~/components/account-detail/account-history/Waterfall'
import Button from '~/components/ui/button'
import { useAppSelector } from '~/hooks/redux'
import useParseTokens from '~/hooks/useParseTokens'
import { useTokenMetadata } from '~/hooks/useTokens'
import {
  selectAccountEvents,
  selectWeb3PublicClient,
} from '~/store/splitsSlice'
import {
  IAccount,
  IAccountEvent,
  IAccountEventCsv,
  ICreateSplitEvent,
  IDistributeDistributionEvent,
  IDistributionEvent,
  IReceiveVestedFundsEvent,
  IRecieveDistributionEvent,
  IRecipientAddedEvent,
  IRecipientRemovedEvent,
  IReleaseVestingFundsEvent,
  IUpdateSplitEvent,
  IVestingModuleCreatedEvent,
  IVestingStreamCreatedEvent,
  IWithdrawalEvent,
  IWarehouseWithdrawEvent,
} from '~/types'
import { CSV_HEADERS, getCsvFormattedHistory } from '~/utils/account'
import { displayBigNumber } from '~/utils/display'
import { getPercentFromBigNumbers } from '~/utils/numbers'
import { displayUsd, displayUsdSuffix, displayUsdTotal } from '~/utils/pricing'
const AccountHistory = ({ account }: { account: IAccount }): JSX.Element => {
  const { address, chainId } = account
  const publicClient = useAppSelector(selectWeb3PublicClient)
  const [csvData, setCsvData] = useState<IAccountEventCsv[]>([])
  const accountEvents = useAppSelector((state) =>
    selectAccountEvents(state, address, chainId),
  )

  useEffect(() => {
    const fetchData = async () => {
      if (!accountEvents || !publicClient) return
      const csvEvents = await getCsvFormattedHistory(
        chainId,
        publicClient,
        accountEvents,
      )
      setCsvData(csvEvents)
    }
    fetchData()
  }, [chainId, accountEvents, publicClient])

  return (
    <div className="w-full space-y-4">
      <div className="flex items-center space-x-4">
        <div className="text-2xl font-medium">Activity</div>
        {accountEvents ? (
          <div className="flex items-center space-x-2">
            {accountEvents && csvData && csvData.length > 0 ? (
              <CSVLink
                data={csvData}
                headers={CSV_HEADERS}
                filename={`0xSplits--export--${address}--network_${chainId}--${new Date().toISOString()}.csv`}
                target={'_blank'}
              >
                <Button size={'xs'} variant={'secondary'}>
                  Download CSV
                </Button>
              </CSVLink>
            ) : (
              <></>
            )}
          </div>
        ) : undefined}
      </div>
      <div className="space-y-3.5">
        {accountEvents ? (
          accountEvents.map((accountEvent, index) => (
            <HistoryItem
              key={`history-item-${index}`}
              index={index}
              event={accountEvent}
            />
          ))
        ) : (
          <LoadingSpinner />
        )}
      </div>
    </div>
  )
}

const HistoryItem = ({
  event,
  index,
}: {
  event: IAccountEvent
  index: number
}) => {
  return (
    <div className={`w-full py-1 text-xs`}>
      {event.type === 'WithdrawalEvent' && (
        <HistoryEventWithdrawal event={event} index={index} />
      )}
      {event.type === 'WarehouseWithdrawEvent' && (
        <HistoryEventWarehouseWithdraw event={event} />
      )}
      {event.type === 'ReceiveDistributionEvent' && (
        <HistoryEventReceiveDistribution event={event} />
      )}
      {event.type === 'DistributeDistributionEvent' && (
        <HistoryEventDistributeDistribution event={event} />
      )}
      {event.type === 'DistributionEvent' && (
        <HistoryEventDistribution event={event} index={index} />
      )}
      {event.type === 'ControlTransferEvent' && (
        <HistoryEventControlTransfer event={event} />
      )}
      {event.type === 'FromUserControlTransferEvent' && (
        <HistoryEventFromUserControlTransfer event={event} />
      )}
      {event.type === 'ToUserControlTransferEvent' && (
        <HistoryEventToUserControlTransfer event={event} />
      )}
      {event.type === 'CreateSplitEvent' && (
        <HistoryEventCreateSplit event={event} index={index} />
      )}
      {event.type === 'UpdateSplitEvent' && (
        <HistoryEventUpdateSplit event={event} index={index} />
      )}
      {event.type === 'RecipientAddedEvent' && (
        <HistoryEventRecipientAdded event={event} />
      )}
      {event.type === 'RecipientRemovedEvent' && (
        <HistoryEventRecipientRemoved event={event} />
      )}
      {event.type === 'CreateVestingModuleEvent' && (
        <HistoryEventCreateVestingModule event={event} />
      )}
      {event.type === 'CreateVestingStreamEvent' && (
        <HistoryEventCreateVestingStream event={event} />
      )}
      {event.type === 'ReleaseVestingFundsEvent' && (
        <HistoryEventReleaseVestingFunds event={event} index={index} />
      )}
      {event.type === 'ReceiveVestedFundsEvent' && (
        <HistoryEventReceiveVestedFunds event={event} index={index} />
      )}
      {event.type === 'CreateWaterfallModuleEvent' && (
        <HistoryEventCreateWaterfall event={event} index={index} />
      )}
      {event.type === 'WaterfallRecipientAddedEvent' && (
        <HistoryEventWaterfallRecipientAdded event={event} />
      )}
      {event.type === 'WaterfallFundsEvent' && (
        <HistoryEventWaterfallDistributed event={event} index={index} />
      )}
      {event.type === 'ReceiveWaterfallFundsEvent' && (
        <HistoryEventReceivedWaterfallDistribution event={event} />
      )}
      {event.type === 'RecoverNonWaterfallFundsEvent' && (
        <HistoryEventRecoverNonWaterfallFunds event={event} />
      )}
      {event.type === 'ReceiveNonWaterfallFundsEvent' && (
        <HistoryEventReceivedNonWaterfallFunds event={event} />
      )}
      {event.type === 'CreateLiquidSplitEvent' && (
        <HistoryEventCreateLiquidSplit event={event} />
      )}
      {event.type === 'LiquidSplitNFTTransferEvent' && (
        <HistoryEventTransferLiquidSplitNFT event={event} index={index} />
      )}
      {event.type === 'LiquidSplitNFTAddedEvent' && (
        <HistoryEventReceivedLiquidSplitNFT event={event} />
      )}
      {event.type === 'LiquidSplitNFTRemovedEvent' && (
        <HistoryEventRemovedLiquidSplitNFT event={event} />
      )}
      {event.type === 'CreateSwapperEvent' && (
        <HistoryEventCreateSwapper event={event} />
      )}
      {event.type === 'SwapperBeneficiaryAddedEvent' && (
        <HistoryEventSwapperBeneficiaryAdded event={event} />
      )}
      {event.type === 'SwapperBeneficiaryRemovedEvent' && (
        <HistoryEventSwapperBeneficiaryRemoved event={event} />
      )}
      {event.type === 'UpdateSwapperBeneficiaryEvent' && (
        <HistoryEventUpdateSwapperBeneficiary event={event} />
      )}
      {event.type === 'UpdateSwapperTokenEvent' && (
        <HistoryEventUpdateSwapperToken event={event} />
      )}
      {event.type === 'SwapFundsEvent' && (
        <HistoryEventSwapFunds event={event} />
      )}
      {event.type === 'ReceiveSwappedFundsEvent' && (
        <HistoryEventReceiveSwappedFunds event={event} />
      )}
      {event.type === 'CreatePassThroughWalletEvent' && (
        <HistoryEventCreatePassThroughWallet event={event} />
      )}
      {event.type === 'UpdatePassThroughAccountEvent' && (
        <HistoryEventUpdatePassThroughAccount event={event} />
      )}
      {event.type === 'PassThroughFundsEvent' && (
        <HistoryEventPassThroughFunds event={event} index={index} />
      )}
      {event.type === 'ReceivePassThroughFundsEvent' && (
        <HistoryEventReceivePassThroughFunds event={event} index={index} />
      )}
      {event.type === 'OwnerSwapDiversifierFundsEvent' && (
        <HistoryEventOwnerSwapDiversifierFunds event={event} index={index} />
      )}
      {event.type === 'ReceiveOwnerSwappedDiversifierFundsEvent' && (
        <HistoryEventReceiveOwnerSwappedDiversifierFunds
          event={event}
          index={index}
        />
      )}
    </div>
  )
}

const HistoryEventWithdrawal = ({
  event,
  index,
}: {
  event: IWithdrawalEvent
  index: number
}) => {
  const { parseTokensToCurrency } = useParseTokens()

  const currencyAmountSummary = parseTokensToCurrency.summary(
    event.balances,
    event.chainId,
  )

  return (
    <HistoryRowItem
      icon={<ArrowDownTrayIcon />}
      color={`text-green-500`}
      text={`Withdrew ${displayUsdTotal(currencyAmountSummary)}`.trim()}
      transactionId={event.transaction}
      timestamp={event.timestamp}
      subrows={
        <>
          {Object.keys(event.balances).map((token, tokenIndex) => (
            <HistoryRowSubItem
              key={`withdrawal-event-${index}-${tokenIndex}`}
              text={
                <Token
                  address={token}
                  amount={event.balances[token]}
                  chainId={event.chainId}
                />
              }
            />
          ))}
        </>
      }
    />
  )
}

const HistoryEventWarehouseWithdraw = ({
  event,
}: {
  event: IWarehouseWithdrawEvent
}) => {
  const { parseTokenToCurrency } = useParseTokens()

  const currencyAmount = parseTokenToCurrency(
    event.token,
    event.amount,
    event.chainId,
  )

  return (
    <HistoryRowItem
      icon={<ArrowDownTrayIcon />}
      color={`text-green-500`}
      text={`Withdrew ${displayUsd(currencyAmount)}`.trim()}
      transactionId={event.transaction}
      timestamp={event.timestamp}
      subrows={
        <HistoryRowSubItem
          text={
            <Token
              address={event.token}
              amount={event.amount}
              chainId={event.chainId}
            />
          }
        />
      }
    />
  )
}

const HistoryEventDistribution = ({
  event,
  index,
}: {
  event: IDistributionEvent
  index: number
}) => {
  return (
    <HistoryRowItem
      icon={<BanknotesIcon />}
      color={`text-purple-500`}
      text={
        <>
          Distributed{' '}
          <Token
            address={event.token}
            amount={event.amount}
            displayUSD
            hasIcon={false}
            chainId={event.chainId}
          />
        </>
      }
      transactionId={event.transaction}
      timestamp={event.timestamp}
      subrows={
        <>
          {event.distributeDistribution?.address && (
            <HistoryEventDistributionSubrow
              address={event.distributeDistribution?.address}
              chainId={event.chainId}
              token={event.token}
              amount={event.distributeDistribution.amount}
              isDistributor={true}
            />
          )}
          {event.receiveDistributions?.map(
            (receiveDistribution, eventIndex) => (
              <HistoryEventDistributionSubrow
                key={`distribution-receiver-${index}-${eventIndex}`}
                address={receiveDistribution.address}
                chainId={event.chainId}
                token={event.token}
                amount={receiveDistribution.amount}
                isDistributor={false}
              />
            ),
          )}
        </>
      }
    />
  )
}

const HistoryEventReceiveDistribution = ({
  event,
}: {
  event: IRecieveDistributionEvent
}) => {
  const tokenMetadata = useTokenMetadata(event.token)
  const { parseTokenToCurrency } = useParseTokens()

  return (
    <HistoryRowItem
      icon={<BanknotesIcon />}
      color={`text-purple-500`}
      text={`Earned ${displayBigNumber({
        amount: event.amount,
        tokenDecimals: tokenMetadata?.decimals,
      })} ${tokenMetadata?.symbol}${displayUsdSuffix(
        parseTokenToCurrency(event.token, event.amount, event.chainId),
      )}`}
      transactionId={event.transaction}
      timestamp={event.timestamp}
      subrows={
        event.split ? (
          <HistoryRowSubItem
            icon={<SplitsAvatar size={16} address={event.split} />}
            text={
              <div>
                <AddressLink
                  address={event.split}
                  chainId={event.chainId}
                  shouldUseDisplayName={true}
                />
                <span> was distributed</span>
              </div>
            }
          />
        ) : undefined
      }
    />
  )
}

const HistoryEventDistributeDistribution = ({
  event,
}: {
  event: IDistributeDistributionEvent
}) => {
  return (
    <HistoryRowItem
      icon={<BanknotesIcon />}
      color={`text-purple-500`}
      text={
        <>
          Earned{' '}
          <Token
            address={event.token}
            amount={event.amount}
            chainId={event.chainId}
            displayUSD
          />
        </>
      }
      transactionId={event.transaction}
      timestamp={event.timestamp}
      subrows={
        event.split ? (
          <HistoryRowSubItem
            icon={<SplitsAvatar size={16} address={event.split} />}
            text={
              <div>
                <span>Distributed </span>
                <AddressLink
                  address={event.split}
                  chainId={event.chainId}
                  shouldUseDisplayName={true}
                />
              </div>
            }
          />
        ) : undefined
      }
    />
  )
}

const HistoryEventCreateSplit = ({
  event,
  index,
}: {
  event: ICreateSplitEvent
  index: number
}) => {
  return (
    <HistoryRowItem
      icon={<UsersIcon />}
      color={'text-blue-500'}
      text={'Split Created'}
      transactionId={event.transaction}
      timestamp={event.timestamp}
      subrows={
        <>
          {event.addedRecipients.map((addedRecipientId, recipientIndex) => (
            <HistoryRowSubItem
              key={`create-split-recipient-${index}-${recipientIndex}`}
              icon={<SplitsAvatar size={16} address={addedRecipientId} />}
              text={
                <div>
                  <AddressLink
                    address={addedRecipientId}
                    chainId={event.chainId}
                    shouldUseDisplayName={true}
                  />
                  <span> added to Split</span>
                </div>
              }
            />
          ))}
        </>
      }
    />
  )
}

const HistoryEventUpdateSplit = ({
  event,
  index,
}: {
  event: IUpdateSplitEvent
  index: number
}) => {
  return (
    <HistoryRowItem
      icon={<PencilSquareIcon />}
      color={'text-yellow-500'}
      text={'Split Updated'}
      transactionId={event.transaction}
      timestamp={event.timestamp}
      subrows={
        <>
          {event.addedRecipients.map((recipientId, recipientIndex) => (
            <HistoryRowSubItem
              key={`update-split-add-recipient-${index}-${recipientIndex}`}
              icon={<SplitsAvatar size={16} address={recipientId} />}
              text={
                <div>
                  <AddressLink
                    address={recipientId}
                    chainId={event.chainId}
                    shouldUseDisplayName={true}
                  />
                  <span> added to Split</span>
                </div>
              }
            />
          ))}
          {event.removedRecipients?.map((recipientId, recipientIndex) => (
            <HistoryRowSubItem
              key={`update-split-removed-recipient-${index}-${recipientIndex}`}
              icon={<SplitsAvatar size={16} address={recipientId} />}
              text={
                <div>
                  <AddressLink
                    address={recipientId}
                    chainId={event.chainId}
                    shouldUseDisplayName={true}
                  />
                  <span> removed from Split</span>
                </div>
              }
            />
          ))}
        </>
      }
    />
  )
}

const HistoryEventRecipientAdded = ({
  event,
}: {
  event: IRecipientAddedEvent
}) => {
  const percentOwnership = getPercentFromBigNumbers(
    event.ownership,
    event.totalAllocation,
    2,
  )

  return (
    <HistoryRowItem
      icon={<UserPlusIcon />}
      color={'text-blue-500'}
      text={'Added to Split'}
      transactionId={event.transaction}
      timestamp={event.timestamp}
      subrows={
        <HistoryRowSubItem
          icon={<SplitsAvatar size={16} address={event.split} />}
          text={
            <div>
              <span>Added as {percentOwnership}% recipient of </span>
              <AddressLink
                address={event.split}
                chainId={event.chainId}
                shouldUseDisplayName={true}
              />
            </div>
          }
        />
      }
    />
  )
}

const HistoryEventRecipientRemoved = ({
  event,
}: {
  event: IRecipientRemovedEvent
}) => {
  return (
    <HistoryRowItem
      icon={<UserMinusIcon />}
      color={'text-red-500'}
      text={'Removed from Split'}
      transactionId={event.transaction}
      timestamp={event.timestamp}
      subrows={
        <HistoryRowSubItem
          icon={<SplitsAvatar size={16} address={event.split} />}
          text={
            <div>
              <span>Removed as a recipient from </span>
              <AddressLink
                address={event.split}
                chainId={event.chainId}
                shouldUseDisplayName={true}
              />
            </div>
          }
        />
      }
    />
  )
}

const HistoryEventCreateVestingModule = ({
  event,
}: {
  event: IVestingModuleCreatedEvent
}) => {
  return (
    <HistoryRowItem
      icon={<PlusSmallIcon />}
      color={'text-blue-500'}
      text={'Vesting Module Created'}
      transactionId={event.transaction}
      timestamp={event.timestamp}
    />
  )
}

const HistoryEventCreateVestingStream = ({
  event,
}: {
  event: IVestingStreamCreatedEvent
}) => {
  return (
    <HistoryRowItem
      icon={<ChartBarIcon />}
      color={'text-purple-500'}
      text={'Vesting Stream Created'}
      transactionId={event.transaction}
      timestamp={event.timestamp}
      subrows={
        <HistoryRowSubItem
          text={
            <Token
              address={event.token}
              amount={event.amount}
              chainId={event.chainId}
              displayUSD
            />
          }
        />
      }
    />
  )
}

const HistoryEventReleaseVestingFunds = ({
  event,
  index,
}: {
  event: IReleaseVestingFundsEvent
  index: number
}) => {
  return (
    <HistoryRowItem
      icon={<BanknotesIcon />}
      color={'text-purple-500'}
      text={'Funds released'}
      transactionId={event.transaction}
      timestamp={event.timestamp}
      subrows={
        <>
          {event.balancesArray?.map((balance, balanceIndex) => (
            <HistoryRowSubItem
              key={`${index}-${balanceIndex}`}
              text={
                <Token
                  address={balance.token}
                  amount={balance.amount}
                  chainId={event.chainId}
                  displayUSD
                />
              }
            />
          ))}
        </>
      }
    />
  )
}

const HistoryEventReceiveVestedFunds = ({
  event,
  index,
}: {
  event: IReceiveVestedFundsEvent
  index: number
}) => {
  return (
    <HistoryRowItem
      icon={<BanknotesIcon />}
      color={'text-purple-500'}
      text={'Vested funds received'}
      transactionId={event.transaction}
      timestamp={event.timestamp}
      subrows={
        <>
          {event.balancesArray?.map((balance, balanceIndex) => (
            <HistoryRowSubItem
              key={`receive-vesting-${index}-${balanceIndex}`}
              text={
                <Token
                  address={balance.token}
                  amount={balance.amount}
                  chainId={event.chainId}
                />
              }
            />
          ))}
        </>
      }
    />
  )
}

export default AccountHistory
