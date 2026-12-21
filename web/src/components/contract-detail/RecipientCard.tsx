import React from 'react'

import { KeyIcon } from '@heroicons/react/20/solid'
import { Info } from 'lucide-react'

import AddressLink from '~/components/AddressLink'
import SplitsAvatar from '~/components/SplitsAvatar'
import Tooltip from '~/components/Tooltip'
import CountUpNumber from '~/components/contract-detail/CountUpNumber'
import FlatChart from '~/components/contract-detail/FlatChart'
import { SupportedChainId } from '~/constants/chains'
import styles from '~/styles/components/contract-detail/RecipientCard.module.scss'
import { IAddress } from '~/types'
import { displayPercentage } from '~/utils/display'
import { SHOW_USD_VALUES } from '~/utils/pricing'
import { cn } from '~/utils/tailwind-utils'

const RecipientCard = ({
  children,
  address,
  chainId,
  ownership = 0,
  resultUSD = 0,
  isController = false,
  showSimulatedResult = false,
  showAmount = false,
  showPercentageLine = false,
  isOtherRecipient = false,
}: {
  children?: JSX.Element | string
  address?: IAddress
  chainId: SupportedChainId
  ownership?: number
  resultUSD?: number
  isController?: boolean
  showSimulatedResult?: boolean
  showAmount?: boolean
  showPercentageLine?: boolean
  isOtherRecipient?: boolean
}) => {
  if (address && children) {
    throw new Error('Only one of address or children should be set')
  }
  return (
    <div
      className={cn(styles['recipient-card'], {
        [styles['with-line-chart']]: showPercentageLine,
      })}
    >
      <div className={styles['recipient-address']}>
        {address ? (
          <>
            <SplitsAvatar address={address} size={20} />
            <AddressLink
              chainId={chainId}
              address={address}
              shouldShortenAddress
              linkCss={styles['recipient-address-link']}
            />
            {isController && (
              <Tooltip content={'Owner of this Split'}>
                <KeyIcon className={styles['recipient-special-icon']} />
              </Tooltip>
            )}
          </>
        ) : (
          <>
            <div>{children}</div>
            {isOtherRecipient && (
              <Tooltip
                content={'Includes past recipients and distributor rewards.'}
              >
                <Info
                  className={`h-3.5 w-3.5 opacity-50 transition hover:opacity-100`}
                />
              </Tooltip>
            )}
          </>
        )}
      </div>
      <div>
        <div className={styles['recipient-card-right']}>
          {SHOW_USD_VALUES && (showSimulatedResult || showAmount) ? (
            <div className={styles['recipient-currency-result']}>
              <CountUpNumber
                number={resultUSD}
                // hasDecimal={resultUSD < 1000}
              ></CountUpNumber>
            </div>
          ) : (
            <span className={styles['recipient-percentage']}>
              {displayPercentage(ownership)}
            </span>
          )}
        </div>
      </div>
      {showPercentageLine && (
        <div className={styles['percentage-line']}>
          <FlatChart ownershipData={[{ label: 'me', value: ownership }]} />
        </div>
      )}
    </div>
  )
}

export default RecipientCard
