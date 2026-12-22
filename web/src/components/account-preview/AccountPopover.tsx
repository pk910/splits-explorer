import React, { useEffect, useState } from 'react'

import { ArrowTopRightOnSquareIcon } from '@heroicons/react/20/solid'
import { Copy } from 'lucide-react'

import Link from '~/components/Link'
import SplitsAvatar from '~/components/SplitsAvatar'
import { DiversifierEarnings } from '~/components/account-detail/account-earnings/DiversifierEarnings'
import { PassThroughWalletEarnings } from '~/components/account-detail/account-earnings/PassThroughWalletEarnings'
import { SplitEarnings } from '~/components/account-detail/account-earnings/SplitEarnings'
import { SwapperEarnings } from '~/components/account-detail/account-earnings/SwapperEarnings'
import { VestingEarnings } from '~/components/account-detail/account-earnings/VestingEarnings'
import WaterfallEarnings from '~/components/account-detail/account-earnings/WaterfallEarnings'
import {
  HoverCard,
  HoverCardContent,
  HoverCardTrigger,
} from '~/components/ui/hover-card'
import { CHAIN_INFO } from '~/constants/chains'
import { loadAccountPreview } from '~/data'
import { useAppDispatch, useAppSelector } from '~/hooks/redux'
import { useDisplayName } from '~/hooks/useENS'
import useParseTokens from '~/hooks/useParseTokens'
import { selectAccount, splitsActions } from '~/store/splitsSlice'
import { IAccount, IAccountType, IBalance, IPassThroughWallet } from '~/types'
import { getUpstreamContracts } from '~/utils/account'
import { getSubtitle } from '~/utils/accountSubtitle'
import {
  getExplorerAddressLinkChainId,
  shortenAddress,
} from '~/utils/addresses'
import { copyToClipboard } from '~/utils/copyToClipboard'
import { captureException } from '~/utils/errors'
import { SHOW_USD_VALUES, displayUsdTotal } from '~/utils/pricing'
import { isSplit } from '~/utils/splits'
import { getUserBalances } from '~/utils/users'

const AccountPopover = ({
  account,
  children,
  align = 'center',
}: {
  account: IAccount
  children: JSX.Element
  align?: 'start' | 'center' | 'end'
}) => {
  return (
    <HoverCard openDelay={500}>
      <HoverCardTrigger>{children}</HoverCardTrigger>
      <HoverCardContent align={align}>
        <AccountPopoverContent account={account} />
      </HoverCardContent>
    </HoverCard>
  )
}

// The preview of an account reads that account's own object and nothing
// else: no related accounts, no events. It is opened by moving the mouse
// over an address, which happens a lot on a list of recipients.
const AccountPopoverContent = ({ account }: { account: IAccount }) => {
  const { address, chainId } = account
  const dispatch = useAppDispatch()

  const fullAccount = useAppSelector((state) =>
    selectAccount(state, address, chainId),
  )
  // Whether the request for the account's file has ended, with or without
  // an account: nothing shows as loading after that.
  const [isSettled, setIsSettled] = useState(false)
  const isKnown = !!fullAccount

  useEffect(() => {
    if (isKnown || !address) return
    let isCanceled = false
    loadAccountPreview(address, chainId)
      .then((loaded) => {
        if (isCanceled) return
        setIsSettled(true)
        if (loaded) dispatch(splitsActions.loadAccounts([loaded]))
      })
      .catch((error) => {
        if (!isCanceled) setIsSettled(true)
        captureException(error)
      })
    return () => {
      isCanceled = true
    }
  }, [address, chainId, dispatch, isKnown])

  return (
    <AccountPopoverContentBody
      account={account}
      isLoading={!!address && !isKnown && !isSettled}
    />
  )
}

const AccountPopoverContentBody = ({
  account,
  isLoading,
}: {
  account: IAccount
  isLoading: boolean
}) => {
  const { address, chainId } = account
  const fullAccount = useAppSelector((state) =>
    selectAccount(state, address, chainId),
  )
  const explorerLink = getExplorerAddressLinkChainId(address, chainId)
  const displayName = useDisplayName(address, chainId)

  const [subtitle, setSubtitle] = useState<string>('')
  useEffect(() => {
    if (
      fullAccount &&
      // Avoid async fetch for most common cases
      !(fullAccount.type === 'user' || isSplit(fullAccount)) &&
      // A diversifier's subtitle lists its output tokens, which are in the
      // objects of its split and that split's swappers: not for a preview.
      fullAccount.type !== 'passThroughWallet'
    ) {
      getSubtitle(fullAccount, chainId).then((subtitle) => {
        if (subtitle)
          setSubtitle(`${subtitle.value} ${subtitle.text.toLowerCase()}`)
      })
    }
  }, [fullAccount, chainId])

  const chainInfo = CHAIN_INFO[chainId]
  const { parseTokensToCurrency } = useParseTokens()

  const numUpstreamContracts = fullAccount
    ? getUpstreamContracts(fullAccount).length
    : 0
  return (
    <div className="flex w-full space-x-2.5 text-sm text-black dark:text-white">
      <div className="mt-0.5">
        <SplitsAvatar address={address} size={32} chainId={chainId} />
      </div>
      <div className="flex flex-grow flex-col space-y-4">
        <div className="flex justify-between space-x-2">
          <div className="flex-grow -space-y-0.5">
            <Link path={`/accounts/${address}`} chainId={chainId}>
              <div className="inline cursor-pointer font-medium leading-tight hover:underline">
                {displayName}
              </div>
            </Link>
            <button
              className="border:none flex items-center space-x-1 text-xs text-gray-500 focus:outline-none"
              onClick={() => copyToClipboard(address, 'Address copied')}
            >
              <div>{shortenAddress(address, 18)}</div>
              <Copy className="w-3 text-primary-500" />
            </button>
          </div>
        </div>
        <div className="space-y-1">
          {explorerLink && (
            <Link path={explorerLink} newTab>
              <div className="flex items-center space-x-1.5">
                <img
                  src={`${chainInfo?.logoUrl}`}
                  alt={chainInfo?.label}
                  width={14}
                  height={14}
                />
                <div>{chainInfo?.label}</div>
                <ArrowTopRightOnSquareIcon className="w-3" />
              </div>
            </Link>
          )}
          <div className="flex items-center space-x-1.5">
            {fullAccount
              ? fullAccount.type !== 'user' && (
                  <div>
                    {isSplit(fullAccount)
                      ? `${fullAccount.memberCount ?? fullAccount.recipients.length} recipients`
                      : subtitle}
                  </div>
                )
              : isLoading && (
                  <div className="h-3.5 w-20 animate-pulse rounded bg-black/5 dark:bg-white/5" />
                )}
          </div>
          {numUpstreamContracts > 0 && (
            <div>{numUpstreamContracts} upstream contracts</div>
          )}
        </div>
        {!SHOW_USD_VALUES ||
        (!fullAccount && !isLoading) ? null : fullAccount ? (
          <AccountPopoverEarnings
            account={fullAccount}
            render={(distributedText: string) => {
              return function AccountEarnings(
                distributed: IBalance,
                balances: IBalance,
              ) {
                return (
                  <div className="space-y-1">
                    <div className="text-gray-500">
                      <span className="font-medium text-black dark:text-white">
                        {displayUsdTotal(
                          parseTokensToCurrency.summary(distributed, chainId),
                        )}
                      </span>{' '}
                      {distributedText}
                    </div>
                    <div className="text-gray-500">
                      <span className="font-medium text-black dark:text-white">
                        {displayUsdTotal(
                          parseTokensToCurrency.summary(balances, chainId),
                        )}
                      </span>{' '}
                      balance
                    </div>
                  </div>
                )
              }
            }}
          />
        ) : (
          <div className="space-y-1 text-sm">
            <div className="h-4 w-28 animate-pulse rounded bg-black/5 dark:bg-white/5" />
            <div className="h-4 w-24 animate-pulse rounded bg-black/5 dark:bg-white/5" />
          </div>
        )}
      </div>
    </div>
  )
}

const AccountPopoverEarnings = ({
  account,
  render,
}: {
  account: IAccountType
  render: (
    distributedText: string,
  ) => (distributed: IBalance, balances: IBalance) => JSX.Element
}) => {
  if (account.type === 'user') {
    // A user's two figures are in the user's own file. The earnings view of
    // the account page also reads every upstream contract, which a preview
    // does not load.
    return render('withdrawn')(account.withdrawn, getUserBalances(account))
  } else if (isSplit(account)) {
    return <SplitEarnings split={account} render={render('distributed')} />
  } else if (account.type === 'waterfall') {
    return (
      <WaterfallEarnings
        waterfallModule={account}
        render={render('distributed')}
      />
    )
  } else if (account.type === 'swapper') {
    return <SwapperEarnings swapper={account} render={render('distributed')} />
  } else if (account.type === 'liquidSplit') {
    return <SplitEarnings split={account} render={render('distributed')} />
  } else if (account.type === 'passThroughWallet') {
    if (account.parentEntityType === 'diversifier') {
      return (
        <DiversifierPopoverEarnings
          passThroughWallet={account}
          render={render('distributed')}
        />
      )
    } else {
      return (
        <PassThroughWalletEarnings
          passThroughWallet={account}
          render={render('distributed')}
        />
      )
    }
  } else if (account.type === 'vesting') {
    return (
      <VestingEarnings vestingModule={account} render={render('distributed')} />
    )
  }
  throw new Error(`Unknown account type`)
}

// A diversifier's figures are those of its split and that split's swappers,
// which are other files: they show only where the page has loaded them.
const DiversifierPopoverEarnings = ({
  passThroughWallet,
  render,
}: {
  passThroughWallet: IPassThroughWallet
  render: (distributed: IBalance, balances: IBalance) => JSX.Element
}) => {
  const split = useAppSelector((state) =>
    selectAccount(
      state,
      passThroughWallet.passThroughAccount,
      passThroughWallet.chainId,
    ),
  )
  if (!split || !isSplit(split)) return null
  return (
    <DiversifierEarnings
      passThroughWallet={passThroughWallet}
      render={render}
    />
  )
}

export default AccountPopover
