import React from 'react'

import { range } from 'lodash'
import moment from 'moment'
import { zeroAddress } from 'viem'

import AccountType from '~/components/AccountType'
import AddressLink from '~/components/AddressLink'
import EmptyState from '~/components/EmptyState'
import InfiniteScroll from '~/components/InfiniteScroll'
import SplitsLink from '~/components/Link'
import { ActivityItemSkeleton } from '~/components/Skeleton'
import SplitsAvatar from '~/components/SplitsAvatar'
import Token from '~/components/Token'
import Tooltip from '~/components/Tooltip'
import { KnownAccountTypesContext } from '~/components/knownAccountTypes'
import { SupportedChainId } from '~/constants/chains'
import useAccountEvents, {
  AccountEventFilters,
  useFeedEvent,
} from '~/hooks/useAccountEvents'
import { IAccountEvent, IAccountType, IAddress, IBalance } from '~/types'
import { getExplorerTransactionLinkChainId } from '~/utils/addresses'
import { getPercentFromBigNumbers } from '~/utils/numbers'

const MAX_FEED_TOKENS = 5

const AccountEventsFeed = ({
  filters,
  renderEvent,
}: {
  filters: AccountEventFilters
  renderEvent: (event: IAccountEvent) => JSX.Element
}): JSX.Element => {
  const { events, hasMore, isInitialLoading, fetchNextPage } =
    useAccountEvents(filters)

  return (
    <div>
      {isInitialLoading ? (
        range(10).map((i) => <ActivityItemSkeleton key={i} />)
      ) : events.length === 0 ? (
        <EmptyState>There are no activity events</EmptyState>
      ) : (
        <InfiniteScroll
          hasNextPage={hasMore}
          isNextPageLoading={isInitialLoading}
          list={events}
          loadNextPage={fetchNextPage}
          renderItem={(event) => (
            <FeedRow event={event} renderEvent={renderEvent} />
          )}
        />
      )}
    </div>
  )
}

const FeedRow = ({
  event,
  renderEvent,
}: {
  event: IAccountEvent
  renderEvent: (event: IAccountEvent) => JSX.Element
}): JSX.Element => {
  const shown = useFeedEvent(event)
  return (
    <KnownAccountTypesContext.Provider value={shown.accountTypes ?? NO_TYPES}>
      <div className="h-[90px] overflow-hidden">{renderEvent(shown)}</div>
    </KnownAccountTypesContext.Provider>
  )
}

const NO_TYPES = {}

export const EventTime = ({ event }: { event: IAccountEvent }) => {
  const date = new Date(event.timestamp * 1000)
  return (
    <Tooltip content={moment(date).format('MMM Do YYYY HH:mm:ss UTC')}>
      <SplitsLink
        path={getExplorerTransactionLinkChainId(
          event.transaction,
          event.chainId,
        )}
        newTab
      >
        <div>{moment.utc(date).fromNow()}</div>
      </SplitsLink>
    </Tooltip>
  )
}

const TokenList = ({
  balances,
  chainId,
}: {
  balances: { token: string; amount: bigint }[]
  chainId: SupportedChainId
}) => {
  const remainingTokenCount = Math.max(balances.length - MAX_FEED_TOKENS, 0)

  return (
    <>
      {balances.slice(0, MAX_FEED_TOKENS).map(({ token, amount }, i) => (
        <Token
          key={`${token}-${i}`}
          address={token}
          amount={amount}
          chainId={chainId}
        />
      ))}
      {remainingTokenCount > 0 && <span>+ {remainingTokenCount} more</span>}
    </>
  )
}

const Balances = ({
  balances,
  chainId,
}: {
  balances: IBalance
  chainId: SupportedChainId
}) => {
  const tokenBalances = Object.entries(balances).map(([token, amount]) => ({
    token,
    amount,
  }))

  if (tokenBalances.length === 0)
    return <Token address={zeroAddress} amount={BigInt(0)} chainId={chainId} />

  return <TokenList balances={tokenBalances} chainId={chainId} />
}

const Module = ({
  type,
  address,
  chainId,
}: {
  type: IAccountType['type']
  address: IAddress
  chainId: SupportedChainId
}) => {
  return (
    <div className="inline space-x-1 whitespace-nowrap">
      <AccountType type={type} size={12} className="inline-block self-center" />
      <AddressLink address={address} chainId={chainId} />
    </div>
  )
}

export const getEventDescription = (event: IAccountEvent) => {
  // User
  switch (event.type) {
    case 'WithdrawalEvent': {
      return (
        <>
          <span>withdrew</span>
          <Balances balances={event.balances} chainId={event.chainId} />
        </>
      )
    }
    case 'WarehouseWithdrawEvent': {
      const balances = { [event.token]: event.amount }
      return (
        <>
          <span>withdrew</span>
          <Balances balances={balances} chainId={event.chainId} />
        </>
      )
    }
    case 'ReceiveDistributionEvent': {
      return (
        <>
          <span>received</span>
          <Token
            address={event.token}
            amount={event.amount}
            chainId={event.chainId}
          />
          <span>from</span>
          <Module type="split" address={event.split} chainId={event.chainId} />
        </>
      )
    }
    case 'DistributeDistributionEvent': {
      return (
        <>
          <span>earned</span>
          <Token
            address={event.token}
            amount={event.amount}
            chainId={event.chainId}
          />
          <span>from</span>
          <Module type="split" address={event.split} chainId={event.chainId} />
        </>
      )
    }
    case 'FromUserControlTransferEvent': {
      return (
        <>
          <span>transferred control of</span>
          <Module type="split" address={event.split} chainId={event.chainId} />
          <span>to</span>
          <Module type="user" address={event.toUser} chainId={event.chainId} />
        </>
      )
    }
    case 'ToUserControlTransferEvent': {
      return (
        <>
          <span>was transferred control of</span>
          <Module type="split" address={event.split} chainId={event.chainId} />
          <span>from</span>
          <Module
            type="user"
            address={event.fromUser}
            chainId={event.chainId}
          />
        </>
      )
    }
    case 'RecipientAddedEvent': {
      return (
        <>
          <span>
            added as{' '}
            {parseFloat(
              getPercentFromBigNumbers(
                event.ownership,
                event.totalAllocation,
                2,
              ).toFixed(2),
            )}
            % recipient to
          </span>
          <Module type="split" address={event.split} chainId={event.chainId} />
        </>
      )
    }
    case 'RecipientRemovedEvent': {
      return (
        <>
          <span>removed from</span>
          <Module type="split" address={event.split} chainId={event.chainId} />
        </>
      )
    }
    case 'WaterfallRecipientAddedEvent': {
      return (
        <>
          <span>added to</span>
          <Module
            type="waterfall"
            address={event.waterfallModule}
            chainId={event.chainId}
          />
        </>
      )
    }
    case 'ReceiveWaterfallFundsEvent': {
      return (
        <>
          <span>received</span>
          <Token
            address={event.token}
            amount={event.amount}
            chainId={event.chainId}
          />
          <span>from</span>
          <Module
            type="waterfall"
            address={event.waterfallModule}
            chainId={event.chainId}
          />
        </>
      )
    }
    case 'ReceiveNonWaterfallFundsEvent': {
      return (
        <>
          <span>received</span>
          <Token
            address={event.token}
            amount={event.amount}
            chainId={event.chainId}
          />
          <span>from</span>
          <Module
            type="waterfall"
            address={event.waterfallModule}
            chainId={event.chainId}
          />
        </>
      )
    }
    case 'SwapperBeneficiaryAddedEvent': {
      return (
        <>
          <span>added as beneficiary of</span>
          <Module
            type="swapper"
            address={event.swapper}
            chainId={event.chainId}
          />
        </>
      )
    }
    case 'SwapperBeneficiaryRemovedEvent': {
      return (
        <>
          <span>removed as beneficiary of</span>
          <Module
            type="swapper"
            address={event.swapper}
            chainId={event.chainId}
          />
        </>
      )
    }
    case 'ReceiveSwappedFundsEvent': {
      return (
        <>
          <span>received swapped</span>
          <Token
            address={event.token}
            amount={event.amount}
            chainId={event.chainId}
          />
          <span>from</span>
          <Module
            type="swapper"
            address={event.swapper}
            chainId={event.chainId}
          />
        </>
      )
    }
    case 'ReceivePassThroughFundsEvent': {
      return (
        <>
          <span>received</span>
          <Balances balances={event.balances} chainId={event.chainId} />
          <span>from</span>
          <Module
            type="passThroughWallet"
            address={event.passThroughWallet}
            chainId={event.chainId}
          />
        </>
      )
    }
    case 'ReceiveOwnerSwappedDiversifierFundsEvent': {
      return (
        <>
          <span>received</span>
          <Balances balances={event.balances} chainId={event.chainId} />
          <span>from</span>
          <Module
            type="passThroughWallet"
            address={event.passThroughWallet}
            chainId={event.chainId}
          />
        </>
      )
    }
    case 'ReceiveVestedFundsEvent': {
      return (
        <>
          <span>received</span>
          <TokenList balances={event.balancesArray} chainId={event.chainId} />
          <span>from</span>
          <Module
            type="vesting"
            address={event.vestingModule}
            chainId={event.chainId}
          />
        </>
      )
    }
    case 'LiquidSplitNFTAddedEvent': {
      return (
        <>
          <span>
            {event.transferType === 'transfer'
              ? 'transferred'
              : event.transferType === 'mint'
                ? 'minted'
                : 'burned'}
          </span>
          {event.transactionsList.map((transaction, index) => (
            <>
              <span>{transaction.amount} NFTs on </span>
              <Module
                key={index}
                type="liquidSplit"
                address={transaction.liquidSplit}
                chainId={event.chainId}
              />
            </>
          ))}
        </>
      )
    }
    case 'LiquidSplitNFTRemovedEvent': {
      return (
        <>
          <span>
            removed from Liquid Split(s):{' '}
            {event.transferType === 'transfer'
              ? 'transferred'
              : event.transferType === 'mint'
                ? 'minted'
                : 'burned'}
          </span>
          {event.transactionsList.map((transaction, index) => (
            <>
              <span>{transaction.amount} NFTs on </span>
              <Module
                key={index}
                type="liquidSplit"
                address={transaction.liquidSplit}
                chainId={event.chainId}
              />
            </>
          ))}
        </>
      )
    }
    // Split
    case 'DistributionEvent': {
      return (
        <>
          <span>distributed</span>
          <Token
            address={event.token}
            amount={event.amount}
            chainId={event.chainId}
          />
        </>
      )
    }
    case 'ControlTransferEvent': {
      return (
        <>
          <span>transferred control from</span>
          <SplitsAvatar
            address={event.fromUser}
            chainId={event.chainId}
            size={14}
            className="inline-block self-center"
          />
          <AddressLink address={event.fromUser} chainId={event.chainId} />
          <span>to</span>
          <SplitsAvatar
            address={event.toUser}
            chainId={event.chainId}
            size={14}
            className="inline-block self-center"
          />
          <AddressLink address={event.toUser} chainId={event.chainId} />
        </>
      )
    }
    case 'CreateSplitEvent':
      return `was created with ${event.addedCount ?? event.addedRecipients.length} recipients`
    case 'UpdateSplitEvent':
      return `was updated${
        (event.addedCount ?? event.addedRecipients.length) > 0
          ? `, ${event.addedCount ?? event.addedRecipients.length} ${
              (event.addedCount ?? event.addedRecipients.length) === 1
                ? 'recipient'
                : 'recipients'
            } added`
          : ''
      }${
        event.removedRecipients?.length
          ? `, ${event.removedRecipients?.length} ${
              (event.addedCount ?? event.addedRecipients.length) === 1
                ? 'recipient'
                : 'recipients'
            } removed`
          : ''
      }`
    // Vesting
    case 'CreateVestingModuleEvent':
      return 'was created'
    case 'CreateVestingStreamEvent': {
      return (
        <>
          <span>vesting stream started</span>
          <Token
            address={event.token}
            amount={event.amount}
            chainId={event.chainId}
          />
        </>
      )
    }
    case 'ReleaseVestingFundsEvent': {
      return (
        <>
          <span>released</span>
          <TokenList balances={event.balancesArray} chainId={event.chainId} />
        </>
      )
    }
    // Waterfall
    case 'CreateWaterfallModuleEvent':
      return `was created with ${event.addedCount ?? event.addedRecipients.length} recipients`
    case 'WaterfallFundsEvent': {
      return (
        <>
          <span>distributed</span>
          <Token
            address={event.token}
            amount={event.amount}
            chainId={event.chainId}
          />
        </>
      )
    }
    case 'RecoverNonWaterfallFundsEvent': {
      return (
        <>
          <span>recovered</span>
          <Token
            address={event.token}
            amount={event.amount}
            chainId={event.chainId}
          />
        </>
      )
    }
    // Liquid Split
    case 'CreateLiquidSplitEvent':
      return 'was created'
    case 'LiquidSplitNFTTransferEvent': {
      return (
        <span>
          {event.transactionsList.length} NFTs{' '}
          {event.transferType === 'transfer'
            ? 'transferred'
            : event.transferType === 'mint'
              ? 'minted'
              : 'burned'}
        </span>
      )
    }
    // Swapper
    case 'CreateSwapperEvent': {
      return (
        <>
          <span>was created with</span>
          <Token address={event.token} chainId={event.chainId} />
          <span>for</span>
          <SplitsAvatar
            address={event.beneficiary}
            chainId={event.chainId}
            size={14}
            className="inline-block self-center"
          />
          <AddressLink address={event.beneficiary} chainId={event.chainId} />
        </>
      )
    }

    case 'UpdateSwapperBeneficiaryEvent': {
      return (
        <>
          <span>beneficiary updated from</span>
          <Module
            type="user"
            address={event.oldBeneficiary}
            chainId={event.chainId}
          />
          <span>to</span>
          <Module
            type="user"
            address={event.newBeneficiary}
            chainId={event.chainId}
          />
        </>
      )
    }
    case 'UpdateSwapperTokenEvent': {
      return (
        <>
          <span>token updated from</span>
          <Token address={event.oldToken} chainId={event.chainId} />
          <span>to</span>
          <Token address={event.newToken} chainId={event.chainId} />
        </>
      )
    }
    case 'SwapFundsEvent': {
      return (
        <>
          <span>swapped</span>
          <Token
            address={event.inputToken}
            amount={event.inputAmount}
            chainId={event.chainId}
          />
          <span>for</span>
          <Token
            address={event.outputToken}
            amount={event.outputAmount}
            chainId={event.chainId}
          />
        </>
      )
    }
    // PassThrough
    case 'CreatePassThroughWalletEvent':
      return 'was created'
    case 'UpdatePassThroughAccountEvent': {
      return (
        <>
          <span>pass through account updated from</span>
          {/* TODO: ensure account is actually a split? */}
          <Module
            type="split"
            address={event.oldPassThroughAccount}
            chainId={event.chainId}
          />
          <span>to</span>
          <Module
            type="split"
            address={event.newPassThroughAccount}
            chainId={event.chainId}
          />
        </>
      )
    }
    case 'PassThroughFundsEvent': {
      return (
        <>
          <span>distributed</span>
          <Balances balances={event.balances} chainId={event.chainId} />
          <span>to</span>
          <SplitsAvatar
            address={event.recipient}
            chainId={event.chainId}
            size={14}
            className="inline-block self-center"
          />
          <AddressLink address={event.recipient} chainId={event.chainId} />
        </>
      )
    }
    case 'OwnerSwapDiversifierFundsEvent': {
      return (
        <>
          <span>distributed</span>
          <Balances balances={event.balances} chainId={event.chainId} />
          <span>by owner</span>
        </>
      )
    }
  }
}

export default AccountEventsFeed
