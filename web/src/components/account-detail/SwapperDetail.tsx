import React from 'react'

import AddressLink from '~/components/AddressLink'
import Link from '~/components/Link'
import LoadingIndicator from '~/components/LoadingIndicator'
import Message from '~/components/Message'
import SplitsAvatar from '~/components/SplitsAvatar'
import {
  OracleRowDisplay,
  RowItem,
  ScaleFactorInfo,
} from '~/components/SwapperDisplay'
import TokenLogo from '~/components/TokenLogo'
import AccountHeader from '~/components/account-detail/AccountHeader'
import AddMissingTokens from '~/components/account-detail/AddMissingTokens'
import ContractDetailContainer from '~/components/account-detail/ContractDetailContainer'
import { SwapperEarnings } from '~/components/account-detail/account-earnings/SwapperEarnings'
import AccountHistory from '~/components/account-detail/account-history/AccountHistory'
import TwoColumnLayout from '~/components/page-layouts/TwoColumnLayout'
import Button from '~/components/ui/button'
import TransactionButton from '~/components/wallet/TransactionButton'
import { ADDRESS_ZERO } from '~/constants/addresses'
import { SupportedChainId } from '~/constants/chains'
import { useAppSelector } from '~/hooks/redux'
import { useDisplayName } from '~/hooks/useENS'
import { useSetPaused as useSetSwapperPaused } from '~/hooks/useSwapperActions'
import { useTokenMetadata } from '~/hooks/useTokens'
import {
  selectAccount,
  selectWeb3Chain,
  selectWeb3ConnectedAddress,
} from '~/store/splitsSlice'
import { IAccount, ISwapper } from '~/types'
import { isMutable } from '~/utils/swapper'

const SwapperDetail = ({ account }: { account: IAccount }): JSX.Element => {
  const { address, chainId } = account
  const chain = useAppSelector(selectWeb3Chain)
  const swapper = useAppSelector((state) =>
    selectAccount(state, address, chainId),
  )
  if (swapper?.type !== 'swapper')
    throw new Error(`Wrong detail page for swapper: ${address}`)

  if (!chain) return <LoadingIndicator />

  return (
    <TwoColumnLayout
      header={<AccountHeader account={account} />}
      leftColumn={
        <>
          <ContractDetailContainer
            account={account}
            contractTabTitle={'Swapper Info'}
            contractBody={
              <div className="space-y-3">
                {isMutable(swapper) && <SwapperOwnerCard swapper={swapper} />}
                <SwapperInfo swapper={swapper} chainId={chainId} />
              </div>
            }
          />
          <AccountHistory account={account} />
        </>
      }
      rightColumn={
        <div className="space-y-4">
          <SwapperEarnings swapper={swapper} />
          <div className="flex justify-end">
            <AddMissingTokens account={swapper} />
          </div>
        </div>
      }
    />
  )
}

const SwapperInfo = ({
  swapper,
  chainId,
}: {
  swapper: ISwapper
  chainId: SupportedChainId
}): JSX.Element => {
  const tokenMetadata = useTokenMetadata(swapper.tokenToBeneficiary)

  return (
    <div className="space-y-8 pt-2">
      <RowItem
        label="Output token"
        value={
          <div className="flex items-center space-x-2">
            <TokenLogo tokenMetadata={tokenMetadata} size={22} />
            <div>{tokenMetadata?.symbol}</div>
          </div>
        }
      />
      <RowItem
        label="Beneficiary"
        value={
          <div className="flex items-center space-x-2">
            <SplitsAvatar address={swapper.beneficiary} size={22} />
            <AddressLink
              address={swapper.beneficiary}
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
            <SplitsAvatar address={swapper.owner} size={22} />
            <AddressLink
              address={swapper.owner}
              chainId={chainId}
              shouldUseDisplayName={true}
            />
          </div>
        }
      />
      <OracleRowDisplay address={swapper.oracle.address} />
      <RowItem
        label="Discounts"
        value={<ScaleFactorInfo swapper={swapper} />}
      />
    </div>
  )
}

const SwapperOwnerCard = ({ swapper }: { swapper: ISwapper }) => {
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)

  const { setPaused } = useSetSwapperPaused(swapper.address)

  const swapperOwner = useDisplayName(swapper.owner, swapper.chainId)

  if (swapper.owner === ADDRESS_ZERO) return <></>

  return (
    <div className="flex flex-col space-y-2">
      {swapper.owner !== connectedAddress ? (
        <Message>
          <p>
            <Link
              path={`/accounts/${swapper.owner}`}
              className={
                'cursor-pointer underline transition hover:opacity-75 focus:outline-none'
              }
            >
              {swapperOwner}
            </Link>{' '}
            can change this Swapper at any time
          </p>
        </Message>
      ) : (
        <Message>
          <div className="w-full items-center space-y-3 md:flex md:justify-between md:space-y-0">
            <p>You control this Swapper</p>
            <div className="flex items-center space-x-3">
              <Link path={`/accounts/${swapper.address}/edit`}>
                <Button variant="tertiary" size="sm" asChild>
                  Edit Swapper
                </Button>
              </Link>

              {/* <SecondaryButton
                compact
                onClick={() =>
                  router.push(
                    getNavigationUri(
                      router,
                      `/accounts/${swapper.address}/transfer`,
                    ),
                  )
                }
              >
                Transfer Control
              </SecondaryButton> */}
              <TransactionButton
                variant="tertiary"
                size="sm"
                chainId={swapper.chainId}
                onClick={() => {
                  setPaused(!swapper.paused)
                }}
              >
                {swapper.paused ? 'Unpause' : 'Pause'}
              </TransactionButton>
            </div>
          </div>
        </Message>
      )}
    </div>
  )
}

export default SwapperDetail
