import React from 'react'

import Link from '~/components/Link'
import Message from '~/components/Message'
import { CHAIN_INFO, SupportedChainId } from '~/constants/chains'
import { useSnapshotLastChange } from '~/hooks/useSnapshot'

export const WITHDRAW_GUIDE_URL =
  'https://github.com/0xSplits/protocol/blob/main/guides/withdraw.md'

// For user balances, earnings and withdrawals, which come from the indexer
// snapshot. Contract balances are read on chain and don't need it.
const SnapshotNotice = ({
  chainId,
}: {
  chainId: SupportedChainId
}): JSX.Element => {
  const lastChange = useSnapshotLastChange(chainId)

  return (
    <Message variant="info" className="mt-4">
      <p>
        Withdrawable balances, earnings and withdrawals come from the indexer
        snapshot, not the chain
        {lastChange
          ? ` (last indexed change on ${CHAIN_INFO[chainId].label}: ${lastChange})`
          : ''}
        . Newer credits are missing, and credits withdrawn later may still show.
        To check or withdraw live balances, follow the{' '}
        <Link path={WITHDRAW_GUIDE_URL} newTab underline>
          withdraw guide
        </Link>
        .
      </p>
    </Message>
  )
}

export default SnapshotNotice
