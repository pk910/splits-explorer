import React from 'react'

import { InformationCircleIcon } from '@heroicons/react/20/solid'

import Link from '~/components/Link'
import Message from '~/components/Message'
import Tooltip from '~/components/Tooltip'
import { CHAIN_INFO, SupportedChainId } from '~/constants/chains'
import { FINALITY_NOTE, useIndexedThrough } from '~/hooks/useSnapshot'

export const WITHDRAW_GUIDE_URL =
  'https://github.com/0xSplits/protocol/blob/main/guides/withdraw.md'

// For user balances, earnings and withdrawals, which come from the indexed
// data. Contract balances are read on chain and don't need it.
//
// Account pages get the full explanation. `compact` is for narrow places
// such as the withdraw dialog: one line, with the explanation behind an
// info icon, and nothing at all while the data is less than an hour old.
const SnapshotNotice = ({
  chainId,
  compact = false,
}: {
  chainId: SupportedChainId
  compact?: boolean
}): JSX.Element | null => {
  const indexed = useIndexedThrough(chainId)
  const chain = CHAIN_INFO[chainId].label

  // The age first, then when and where that is.
  const asOf =
    indexed?.age && indexed.date
      ? `Balances are ${indexed.age} old: ${indexed.date} (${chain}, ${indexed.block}).`
      : indexed
        ? `${chain} is indexed through ${indexed.text}.`
        : ''
  const delay = indexed?.frozen
    ? `${chain} is not indexed any further, so later changes are missing.`
    : FINALITY_NOTE
  const explanation = `Withdrawable balances, earnings and withdrawals come from indexed data, not directly from the chain. ${asOf} ${delay}`

  if (compact) {
    // Data of the last hour needs no notice in a dialog.
    if (!indexed?.age || !indexed.stale) return null
    return (
      <div className="flex items-center gap-1 text-xs text-gray-500 dark:text-gray-400">
        <span>
          Balances are {indexed.age} old ({indexed.block})
        </span>
        <Tooltip
          content={
            <div className="max-w-xs text-xs/5">
              {explanation} To check or withdraw live balances, follow the
              withdraw guide.
            </div>
          }
        >
          <Link path={WITHDRAW_GUIDE_URL} newTab className="flex items-center">
            <InformationCircleIcon
              className="size-4"
              aria-label="About these balances"
            />
          </Link>
        </Tooltip>
      </div>
    )
  }

  return (
    <Message variant="info" className="mt-4">
      <p>
        {explanation} To check or withdraw live balances, follow the{' '}
        <Link path={WITHDRAW_GUIDE_URL} newTab underline>
          withdraw guide
        </Link>
        .
      </p>
    </Message>
  )
}

export default SnapshotNotice
