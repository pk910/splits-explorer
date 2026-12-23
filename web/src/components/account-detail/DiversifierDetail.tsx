import React from 'react'

import AddressLink from '~/components/AddressLink'
import Link from '~/components/Link'
import LoadingIndicator from '~/components/LoadingIndicator'
import Message from '~/components/Message'
import SplitsAvatar from '~/components/SplitsAvatar'
import {
  OracleRowDisplay,
  ScaleFactorInfo,
  RowItem,
} from '~/components/SwapperDisplay'
import TokenLogo from '~/components/TokenLogo'
import YouTag from '~/components/YouTag'
import AccountHeader from '~/components/account-detail/AccountHeader'
import AddMissingTokens from '~/components/account-detail/AddMissingTokens'
import ContractDetailContainer from '~/components/account-detail/ContractDetailContainer'
import { DiversifierEarnings } from '~/components/account-detail/account-earnings/DiversifierEarnings'
import AccountHistory from '~/components/account-detail/account-history/AccountHistory'
import TwoColumnLayout from '~/components/page-layouts/TwoColumnLayout'
import Button from '~/components/ui/button'
import { ADDRESS_ZERO } from '~/constants/addresses'
import { SupportedChainId } from '~/constants/chains'
import { useAppSelector } from '~/hooks/redux'
import { useDisplayName } from '~/hooks/useENS'
import { useSetPaused as useSetDiversifierPaused } from '~/hooks/usePassThroughWalletActions'
import { useTokenMetadata } from '~/hooks/useTokens'
import {
  selectAccount,
  selectAccounts,
  selectWeb3Chain,
  selectWeb3ConnectedAddress,
} from '~/store/splitsSlice'
import {
  IAccount,
  IOracle,
  IPassThroughWallet,
  IRecipient,
  ISplit,
  ISwapper,
} from '~/types'
import { validateSplit, validateSwapper } from '~/utils/account'
import { displayPercentage } from '~/utils/display'
import { isMutable } from '~/utils/passThroughWallet'
import { sortRecipients } from '~/utils/splits'

const DiversifierDetail = ({ account }: { account: IAccount }): JSX.Element => {
  const { address, chainId } = account
  const chain = useAppSelector(selectWeb3Chain)
  const passThroughWallet = useAppSelector((state) =>
    selectAccount(state, address, chainId),
  )
  if (passThroughWallet?.type !== 'passThroughWallet')
    throw new Error(`Wrong detail page for diversifier: ${address}`)

  if (!chain) return <LoadingIndicator />

  return (
    <TwoColumnLayout
      header={<AccountHeader account={account} />}
      leftColumn={
        <>
          <ContractDetailContainer
            account={account}
            contractTabTitle={'Diversifier Info'}
            relatedAccountsTitle={'Related contracts'}
            contractBody={
              <div className="space-y-3">
                {isMutable(passThroughWallet) && (
                  <DiversifierOwnerCard passThroughWallet={passThroughWallet} />
                )}
                <DiversifierInfo
                  passThroughWallet={passThroughWallet}
                  chainId={chainId}
                />
              </div>
            }
          />
          <AccountHistory account={account} />
        </>
      }
      rightColumn={
        <div className="space-y-4">
          <DiversifierEarnings passThroughWallet={passThroughWallet} />
          <div className="flex justify-end">
            <AddMissingTokens account={passThroughWallet} />
          </div>
        </div>
      }
    />
  )
}

const DiversifierOwnerCard = ({
  passThroughWallet,
}: {
  passThroughWallet: IPassThroughWallet
}) => {
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)

  const { setPaused } = useSetDiversifierPaused(passThroughWallet.address)

  const diversifierOwner = useDisplayName(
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
              {diversifierOwner}
            </Link>{' '}
            can change this Diversifier at any time
          </p>
        </Message>
      ) : (
        <Message>
          <div className="w-full items-center space-y-3 md:flex md:justify-between md:space-y-0">
            <p>You control this Diversifier</p>
            <div className="flex items-center space-x-3">
              <Link path={`/accounts/${passThroughWallet.address}/edit`}>
                <Button variant="secondaryAction" size="sm" asChild>
                  Edit Diversifier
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
              <Button
                variant="secondaryAction"
                size="sm"
                onClick={() => {
                  setPaused(!passThroughWallet.paused)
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

const DiversifierInfo = ({
  passThroughWallet,
  chainId,
}: {
  passThroughWallet: IPassThroughWallet
  chainId: SupportedChainId
}): JSX.Element => {
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)
  const split = validateSplit(
    useAppSelector((state) =>
      selectAccount(state, passThroughWallet.passThroughAccount, chainId),
    ),
  )
  if (!split)
    throw new Error(
      `Invalid address for diversifier split: ${passThroughWallet.address} - ${passThroughWallet.passThroughAccount}`,
    )

  const splitRecipientAddresses = split.recipients.map(
    (recipient) => recipient.address,
  )
  const splitRecipientAccounts = useAppSelector((state) =>
    selectAccounts(
      state,
      splitRecipientAddresses.map((address) => ({
        address,
        chainId,
      })),
    ),
  )
  const swappers = splitRecipientAccounts.filter(
    (account) => account?.type === 'swapper',
  ) as ISwapper[]

  const sortedSplitRecipients = sortRecipients(split.recipients, undefined)

  if (!split) return <></>

  return (
    <div className="space-y-8 pt-2">
      <RowItem
        label="Destinations"
        value={
          <div className="borde-gray-200 divide-y divide-gray-200 overflow-hidden rounded border dark:divide-gray-700 dark:border-gray-700">
            {sortedSplitRecipients.map((recipient, index) => (
              <DiversifierBeneficiary
                key={`beneficiary-${index}`}
                split={split}
                recipient={recipient}
                chainId={chainId}
              />
            ))}
          </div>
        }
      />
      <RowItem
        label="Owner"
        value={
          <div className="flex items-center space-x-2">
            {passThroughWallet.owner === ADDRESS_ZERO ? (
              'None'
            ) : (
              <>
                <SplitsAvatar address={passThroughWallet.owner} size={22} />
                <AddressLink
                  address={passThroughWallet.owner}
                  chainId={chainId}
                  shouldUseDisplayName={true}
                />
                {connectedAddress === passThroughWallet.owner && (
                  <YouTag classes={'text-[12px]'} />
                )}
              </>
            )}
          </div>
        }
      />
      <DiversifierOracleInfo split={split} />
      {swappers.length > 0 && (
        <RowItem
          label="Discounts"
          // TODO: what to do about this? only displaying first swapper. should we show
          // combo of all? they'll all be the same at creation but maybe could have
          // different settings over time
          value={<ScaleFactorInfo swapper={swappers[0]} />}
        />
      )}
    </div>
  )
}

const DiversifierBeneficiary = ({
  split,
  recipient,
  chainId,
}: {
  split: ISplit
  recipient: IRecipient
  chainId: SupportedChainId
}): JSX.Element => {
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)
  const swapper = validateSwapper(
    useAppSelector((state) => selectAccount(state, recipient.address, chainId)),
  )
  const beneficiaryAddress = swapper ? swapper.beneficiary : recipient.address
  const outputTokenMetadata = useTokenMetadata(swapper?.tokenToBeneficiary)

  return (
    <div className="space-y-3 overflow-clip p-3 text-xs">
      <div className="grid grid-cols-2 gap-4">
        <div className="text-black dark:text-white">Share of income</div>
        <div className="text-gray-500">
          {displayPercentage(recipient.ownership, 2, split.totalOwnership)}
        </div>
      </div>
      {swapper && (
        <div className="grid grid-cols-2 gap-4">
          <div className="text-black dark:text-white">Output token</div>
          <div className="flex items-center space-x-1 text-gray-500">
            <TokenLogo tokenMetadata={outputTokenMetadata} size={18} />
            <div>{outputTokenMetadata?.symbol}</div>
          </div>
        </div>
      )}
      <div className="grid grid-cols-2 gap-4">
        <div className="text-black dark:text-white">Beneficiary</div>
        <div className="flex items-center space-x-1 text-gray-500">
          <SplitsAvatar address={beneficiaryAddress} size={18} />
          <AddressLink
            address={beneficiaryAddress}
            chainId={chainId}
            shouldUseDisplayName={true}
          />
          {connectedAddress === beneficiaryAddress && (
            <YouTag classes={'text-[12px]'} />
          )}
        </div>
      </div>
    </div>
  )
}

type OracleMapping = {
  [address: string]: IOracle
}

const DiversifierOracleInfo = ({ split }: { split: ISplit }): JSX.Element => {
  const recipientAccounts = useAppSelector((state) =>
    selectAccounts(
      state,
      split.recipients.map(({ address }) => ({
        address,
        chainId: split.chainId,
      })),
    ),
  )
  const oracleMapping = recipientAccounts.reduce((acc, account) => {
    if (account?.type === 'swapper') {
      if (!acc[account.oracle.address]) {
        acc[account.oracle.address] = account.oracle
      }
    }

    return acc
  }, {} as OracleMapping)

  // TODO: how do we actually want to handle different oracles within a single diversifier?
  return (
    <>
      {Object.values(oracleMapping).map((oracle, index) => (
        <OracleRowDisplay key={`oracle-${index}`} address={oracle.address} />
      ))}
    </>
  )
}

export default DiversifierDetail
