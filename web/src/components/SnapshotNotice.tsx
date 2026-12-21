import React from 'react'

import Link from '~/components/Link'
import Message from '~/components/Message'
import { CHAIN_INFO, SupportedChainId } from '~/constants/chains'
import { FINALITY_NOTE, useIndexedThrough } from '~/hooks/useSnapshot'

export const WITHDRAW_GUIDE_URL =
  'https://github.com/0xSplits/protocol/blob/main/guides/withdraw.md'

// For user balances, earnings and withdrawals, which come from the indexed
// data. Contract balances are read on chain and don't need it.
const SnapshotNotice = ({
  chainId,
}: {
  chainId: SupportedChainId
}): JSX.Element => {
  const indexed = useIndexedThrough(chainId)
  const chain = CHAIN_INFO[chainId].label

  return (
    <Message variant="info" className="mt-4">
      <p>
        Withdrawable balances, earnings and withdrawals come from indexed data,
        not directly from the chain
        {indexed ? `. ${chain} is indexed through ${indexed.text}` : ''}.{' '}
        {indexed?.frozen
          ? `${chain} is not indexed any further, so later changes are missing.`
          : FINALITY_NOTE}{' '}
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
