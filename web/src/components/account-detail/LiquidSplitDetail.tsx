import React from 'react'

import Image from 'next/image'

import LoadingIndicator from '~/components/LoadingIndicator'
import AccountHeader from '~/components/account-detail/AccountHeader'
import AddMissingTokens from '~/components/account-detail/AddMissingTokens'
import ContractDetailContainer from '~/components/account-detail/ContractDetailContainer'
import SplitRecipients from '~/components/account-detail/SplitRecipients'
import SponsorBadge from '~/components/account-detail/SponsorBadge'
import { SplitEarnings } from '~/components/account-detail/account-earnings/SplitEarnings'
import AccountHistory from '~/components/account-detail/account-history/AccountHistory'
import TwoColumnLayout from '~/components/page-layouts/TwoColumnLayout'
import { SupportedChainId } from '~/constants/chains'
import { useAppSelector } from '~/hooks/redux'
import { selectAccount, selectWeb3Chain } from '~/store/splitsSlice'
import { IAccount, ILiquidSplit } from '~/types'
import { getOpenseaLink } from '~/utils/liquidSplit'
import { isSplitSponsor } from '~/utils/splits'

const LiquidSplitDetail = ({ account }: { account: IAccount }): JSX.Element => {
  const { address, chainId } = account

  const chain = useAppSelector(selectWeb3Chain)
  const liquidSplit = useAppSelector((state) =>
    selectAccount(state, address, chainId),
  )
  if (liquidSplit?.type !== 'liquidSplit')
    throw new Error(`Wrong detail page for liquid split: ${address}`)

  const sponsorshipBadge = isSplitSponsor(liquidSplit) ? (
    <SponsorBadge split={liquidSplit} />
  ) : undefined
  const openseaLink = chain ? getOpenseaLink(address, chain.id) : ''

  if (!chain) return <LoadingIndicator />

  return (
    <TwoColumnLayout
      header={
        <>
          <AccountHeader account={account} badge={sponsorshipBadge} />
        </>
      }
      leftColumn={
        <>
          <ContractDetailContainer
            account={account}
            contractTabTitle={'Liquid Split Holders'}
            contractBody={
              <>
                {openseaLink ? (
                  <a
                    href={openseaLink}
                    target="_blank"
                    rel="noreferrer"
                    className="group flex items-center space-x-2 overflow-hidden rounded bg-[#000000] p-1 text-white"
                  >
                    <LogoBar liquidSplit={liquidSplit} chainId={chain.id} />
                  </a>
                ) : (
                  <LogoBar liquidSplit={liquidSplit} chainId={chain.id} />
                )}
                <SplitRecipients
                  id={liquidSplit.address}
                  chainId={chainId}
                  recipients={liquidSplit.holders}
                  displayMenu={true}
                />
              </>
            }
          />
          <AccountHistory account={account} />
        </>
      }
      rightColumn={
        <div className="space-y-4">
          <SplitEarnings split={liquidSplit} />
          <div className="flex justify-end">
            <AddMissingTokens account={liquidSplit} />
          </div>
        </div>
      }
    />
  )
}

const LogoBar = ({
  liquidSplit,
  chainId,
}: {
  liquidSplit: ILiquidSplit
  chainId: SupportedChainId
}): JSX.Element => {
  const openseaLink = getOpenseaLink(liquidSplit.address, chainId)

  return (
    <div className="flex items-center space-x-4">
      <Image
        src={liquidSplit.encodedSvgLogo || '/logo_dark.svg'}
        alt={`Liquid Split ${liquidSplit.address}`}
        width={40}
        height={40}
        className="rounded"
      />
      <div className="flex-grow items-center justify-between md:flex">
        <div>
          {!liquidSplit.isFactoryGenerated
            ? 'This Liquid Split was created by a third party'
            : 'Liquid Split NFTs are transferrable'}
        </div>
        {!openseaLink && (
          <div className="text-sm font-medium text-blue-500">
            View on Opensea ↗
          </div>
        )}
      </div>
    </div>
  )
}

export default LiquidSplitDetail
