import React from 'react'

import { ArrowTopRightOnSquareIcon } from '@heroicons/react/20/solid'

import {
  CHAIN_INFO,
  SupportedChain,
  SupportedChainId,
} from '~/constants/chains'
import {
  getExplorerTransactionLink,
  getExplorerTransactionLinkChainId,
} from '~/utils/addresses'

export const WalletApprovalPendingMessage = ({
  message,
}: {
  message: string
}): JSX.Element => {
  return (
    <div className="text-sm">
      <div>{message}</div>
      <div className="text-gray-400">Waiting for wallet approval</div>
    </div>
  )
}

export const TransactionPendingMessage = ({
  chain,
  message,
  transactionId,
}: {
  chain: SupportedChain | undefined
  message: string
  transactionId: string
}): JSX.Element => {
  const explorerLink = getExplorerTransactionLink(transactionId, chain)
  return (
    <div className="text-sm">
      <div>{message}</div>
      <a
        href={explorerLink}
        target="_blank"
        rel="noreferrer"
        className="flex items-center text-gray-400"
      >
        View transaction
        <ArrowTopRightOnSquareIcon className="ml-1 h-3 w-3" />
      </a>
    </div>
  )
}

// Keeps a confirmation on screen until the user dismisses it, for changes the
// Explorer shows only later, once their block is final: a new contract's
// address, or a split's new recipients.
export const UNTIL_DISMISSED = {
  duration: Infinity,
  action: { label: 'Dismiss', onClick: () => undefined },
}

// Shown once the receipt confirms a transaction. Only final blocks are
// indexed, so the Explorer shows the transaction and what it changed later.
export const TransactionConfirmedMessage = ({
  chainId,
  message,
  transactionId,
  address,
  note,
}: {
  chainId: number
  message: string
  transactionId: string | null | undefined
  address?: string
  note?: string
}): JSX.Element => {
  const explorerLink = getExplorerTransactionLinkChainId(
    transactionId,
    chainId as SupportedChainId,
  )
  return (
    <div className="text-sm">
      <div>
        {message} on {CHAIN_INFO[chainId as SupportedChainId].label}
      </div>
      {address && <div className="break-all font-mono text-xs">{address}</div>}
      {note && <div className="text-xs">{note}</div>}
      {explorerLink && (
        <a
          href={explorerLink}
          target="_blank"
          rel="noreferrer"
          className="flex items-center text-gray-400"
        >
          View transaction
          <ArrowTopRightOnSquareIcon className="ml-1 h-3 w-3" />
        </a>
      )}
    </div>
  )
}
