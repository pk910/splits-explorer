import React from 'react'

import AddressLink from '~/components/AddressLink'
import Link from '~/components/Link'
import LoadingIndicator from '~/components/LoadingIndicator'
import Message from '~/components/Message'
import SplitsAvatar from '~/components/SplitsAvatar'
import { RowItem } from '~/components/SwapperDisplay'
import AccountHeader from '~/components/account-detail/AccountHeader'
import AddMissingTokens from '~/components/account-detail/AddMissingTokens'
import ContractDetailContainer from '~/components/account-detail/ContractDetailContainer'
import { PassThroughWalletEarnings } from '~/components/account-detail/account-earnings/PassThroughWalletEarnings'
import AccountHistory from '~/components/account-detail/account-history/AccountHistory'
import TwoColumnLayout from '~/components/page-layouts/TwoColumnLayout'
import Button from '~/components/ui/button'
import { ADDRESS_ZERO } from '~/constants/addresses'
import { SupportedChainId } from '~/constants/chains'
import { useAppSelector } from '~/hooks/redux'
import { useDisplayName } from '~/hooks/useENS'
import { useSetPaused as useSetPassThroughWalletPaused } from '~/hooks/usePassThroughWalletActions'
import { useSwitchConnectedNetwork } from '~/hooks/utils'
import {
  selectAccount,
  selectIsChainMismatch,
  selectWeb3Chain,
  selectWeb3ConnectedAddress,
} from '~/store/splitsSlice'
import { IAccount, IPassThroughWallet } from '~/types'
import { isMutable } from '~/utils/passThroughWallet'

const PassThroughWalletDetail = ({
  account,
}: {
  account: IAccount
}): JSX.Element => {
  const { address, chainId } = account
  const chain = useAppSelector(selectWeb3Chain)
  const passThroughWallet = useAppSelector((state) =>
    selectAccount(state, address, chainId),
  )

  if (passThroughWallet?.type !== 'passThroughWallet')
    throw new Error(`Wrong detail page for passThroughWallet: ${address}`)

  if (!chain) return <LoadingIndicator />

  return (
    <TwoColumnLayout
      header={<AccountHeader account={account} />}
      leftColumn={
        <>
          <ContractDetailContainer
            account={account}
            contractTabTitle={'Pass Through Wallet Info'}
            contractBody={
              <div className="space-y-3">
                {isMutable(passThroughWallet) && (
                  <PassThroughWalletOwnerCard
                    passThroughWallet={passThroughWallet}
                  />
                )}
                <PassThroughWalletInfo
                  passThroughWallet={passThroughWallet}
                  chainId={chain?.id}
                />
              </div>
            }
          />
          <AccountHistory account={account} />
        </>
      }
      rightColumn={
        <div className="space-y-4">
          <PassThroughWalletEarnings passThroughWallet={passThroughWallet} />
          <div className="flex justify-end">
            <AddMissingTokens account={passThroughWallet} />
          </div>
        </div>
      }
    />
  )
}

const PassThroughWalletInfo = ({
  passThroughWallet,
  chainId,
}: {
  passThroughWallet: IPassThroughWallet
  chainId: SupportedChainId
}): JSX.Element => {
  return (
    <div className="space-y-8 pt-2">
      <RowItem
        label="Beneficiary"
        value={
          <div className="flex items-center space-x-2">
            <SplitsAvatar
              address={passThroughWallet.passThroughAccount}
              chainId={chainId}
              size={22}
            />
            <AddressLink
              address={passThroughWallet.passThroughAccount}
              chainId={chainId}
              shouldUseDisplayName={true}
            />
          </div>
        }
      />
      <RowItem
        label="Owner"
        value={
          <div className="flex items-center space-x-2">
            <SplitsAvatar
              address={passThroughWallet.owner}
              chainId={chainId}
              size={22}
            />
            <AddressLink
              address={passThroughWallet.owner}
              chainId={chainId}
              shouldUseDisplayName={true}
            />
          </div>
        }
      />
      <RowItem
        label="Status"
        value={<div>{passThroughWallet.paused ? 'Paused' : 'Unpaused'}</div>}
      />
    </div>
  )
}

const PassThroughWalletOwnerCard = ({
  passThroughWallet,
}: {
  passThroughWallet: IPassThroughWallet
}) => {
  const { setPaused } = useSetPassThroughWalletPaused(passThroughWallet.address)
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)
  const chain = useAppSelector(selectWeb3Chain)
  const switchNetwork = useSwitchConnectedNetwork()
  const isChainMismatch = useAppSelector(selectIsChainMismatch)

  const owner = useDisplayName(
    passThroughWallet.owner,
    passThroughWallet.chainId,
  )

  if (passThroughWallet.owner === ADDRESS_ZERO) return <></>

  return (
    <div>
      {passThroughWallet.owner !== connectedAddress ? (
        <Message>
          <p>
            <Link
              path={`/accounts/${passThroughWallet.owner}`}
              className={
                'cursor-pointer underline transition hover:opacity-75 focus:outline-none'
              }
            >
              {owner}
            </Link>{' '}
            can change this Pass Through Wallet at any time
          </p>
        </Message>
      ) : (
        <Message>
          <div className="w-full items-center space-y-3 md:flex md:justify-between md:space-y-0">
            <p>You control this Pass Through Wallet</p>
            <div className="flex items-center space-x-3">
              {/* TODO: handle chain mismatch in modular component */}
              <Button
                variant="secondary"
                onClick={() => {
                  if (isChainMismatch) {
                    switchNetwork(chain?.id)
                  } else {
                    setPaused(!passThroughWallet.paused)
                  }
                }}
              >
                {passThroughWallet.paused ? 'Unpause' : 'Pause'}
              </Button>
            </div>
          </div>
        </Message>
      )}
    </div>
  )
}

export default PassThroughWalletDetail
