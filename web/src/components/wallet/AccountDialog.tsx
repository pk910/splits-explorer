import React from 'react'

import { IdentificationIcon, Square2StackIcon } from '@heroicons/react/20/solid'
import Image from 'next/image'

import AccountType from '~/components/AccountType'
import List from '~/components/List'
import Tooltip from '~/components/Tooltip'
import { SplitsDialogContent } from '~/components/ui/dialog'
import { CHAIN_INFO, SupportedChainId } from '~/constants/chains'
import { useAppSelector } from '~/hooks/redux'
import { useDisplayName } from '~/hooks/useENS'
import {
  selectAccounts,
  selectAccountMultichain,
  selectIsLoadingAddress,
} from '~/store/splitsSlice'
import { IAccount, IAddress } from '~/types'
import {
  dedupAccounts,
  getControllingContracts,
  getUpstreamContracts,
} from '~/utils/account'
import { shortenAddress } from '~/utils/addresses'
import { copyToClipboard } from '~/utils/copyToClipboard'

export const AccountListItem = ({
  address,
  chainId,
  isConnected,
}: {
  address: IAddress
  chainId?: SupportedChainId
  isConnected?: boolean
}): JSX.Element => {
  const displayName = useDisplayName(address, chainId)
  return (
    <div className="flex items-center space-x-2">
      <div className="text-sm">{displayName}</div>
      {isConnected && (
        <div className="hidden md:flex">
          <Tooltip content={'Connected wallet'}>
            <IdentificationIcon className="w-4 text-green-500" />
          </Tooltip>
        </div>
      )}
    </div>
  )
}

const AccountEarningFromDialogContent = ({
  address,
  upstreamAccounts,
  onBack,
}: {
  address: IAddress
  upstreamAccounts: IAccount[]
  onBack: () => void
}) => {
  const fullUpstreamAccounts = useAppSelector((state) =>
    selectAccounts(state, upstreamAccounts),
  )

  return (
    <SplitsDialogContent id="earningFrom" title="Earning from" onBack={onBack}>
      <>
        <div>These are the contracts {useDisplayName(address)} earns from.</div>
        <List
          emptyListText="No contracts"
          items={fullUpstreamAccounts.map((upstreamAccount) => {
            return {
              id: upstreamAccount.address,
              content: (
                <AccountListItem
                  address={upstreamAccount.address}
                  chainId={upstreamAccount.chainId}
                />
              ),
              image: <AccountType type={upstreamAccount.type} />,
              actionIcon: (
                <Image
                  src={CHAIN_INFO[upstreamAccount.chainId].logoUrl}
                  alt={CHAIN_INFO[upstreamAccount.chainId].label}
                  width={20}
                  height={20}
                  className="rounded-full"
                />
              ),
              href: {
                path: `/accounts/${upstreamAccount.address}?chainId=${upstreamAccount.chainId}`,
                newTab: false,
              },
            }
          })}
        />
      </>
    </SplitsDialogContent>
  )
}

const AccountControllingDialogContent = ({
  address,
  controllingAccounts,
  onBack,
}: {
  address: IAddress
  controllingAccounts: IAccount[]
  onBack: () => void
}) => {
  const fullControllingAccounts = useAppSelector((state) =>
    selectAccounts(state, controllingAccounts),
  )

  return (
    <SplitsDialogContent id="controlling" title="Controlling" onBack={onBack}>
      <>
        <div>
          These are the contracts {useDisplayName(address)} controls. You can
          edit these contracts at any time.
        </div>

        <List
          emptyListText="No contracts"
          items={fullControllingAccounts.map((controllingAccount) => {
            return {
              id: controllingAccount.address,
              content: (
                <AccountListItem
                  address={controllingAccount.address}
                  chainId={controllingAccount.chainId}
                />
              ),
              image: (
                <AccountType
                  type={controllingAccount.type}
                  parentEntityType={controllingAccount.parentEntityType}
                />
              ),
              actionIcon: (
                <Image
                  src={CHAIN_INFO[controllingAccount.chainId].logoUrl}
                  alt={CHAIN_INFO[controllingAccount.chainId].label}
                  width={20}
                  height={20}
                  className="rounded-full"
                />
              ),
              href: {
                path: `/accounts/${controllingAccount.address}?chainId=${controllingAccount.chainId}`,
                newTab: false,
              },
            }
          })}
        />
      </>
    </SplitsDialogContent>
  )
}

export type AccountDialogState = 'earningFrom' | 'controlling' | undefined

export const AccountDialogContent = ({
  address,
  state,
  setState,
}: {
  address: IAddress
  state: AccountDialogState
  setState: (dialog: AccountDialogState) => void
}) => {
  const displayName = useDisplayName(address)
  const accounts = useAppSelector((state) =>
    selectAccountMultichain(state, address),
  )
  const isLoading = useAppSelector((state) =>
    selectIsLoadingAddress(state, address),
  )

  const controllingAccounts = dedupAccounts(
    accounts.flatMap((account) =>
      getControllingContracts(account).map((address) => ({
        address,
        chainId: account.chainId,
      })),
    ),
  )
  const upstreamAccounts = dedupAccounts(
    accounts.flatMap((account) =>
      getUpstreamContracts(account).map((address) => ({
        address,
        chainId: account.chainId,
      })),
    ),
  )

  if (state === 'earningFrom') {
    return (
      <AccountEarningFromDialogContent
        upstreamAccounts={upstreamAccounts}
        address={address}
        onBack={() => setState(undefined)}
      />
    )
  }
  if (state === 'controlling') {
    return (
      <AccountControllingDialogContent
        controllingAccounts={controllingAccounts}
        address={address}
        onBack={() => setState(undefined)}
      />
    )
  }
  return (
    <SplitsDialogContent id="accountDescription" title={displayName}>
      <>
        <List
          header="Contracts"
          items={[
            {
              content: 'Earning from',
              onClick: () => setState('earningFrom'),
              isProcessing: isLoading,
              meta: upstreamAccounts.length.toString(),
            },
            {
              content: 'Controlling',
              isProcessing: isLoading,
              onClick: () => setState('controlling'),
              meta: controllingAccounts.length.toString(),
            },
          ]}
        />
        <List
          items={[
            {
              content: 'Copy address',
              onClick: () => copyToClipboard(address, 'Address copied!'),
              meta: shortenAddress(address),
              actionIcon: <Square2StackIcon className="h-4 w-4" />,
            },
          ]}
        />
      </>
    </SplitsDialogContent>
  )
}
