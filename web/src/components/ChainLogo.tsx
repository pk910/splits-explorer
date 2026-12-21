import React from 'react'

import { cva, VariantProps } from 'class-variance-authority'
import Image from 'next/image'

import SplitsLink from '~/components/Link'
import Tooltip from '~/components/Tooltip'
import { CHAIN_INFO, SupportedChainId } from '~/constants/chains'
import { IAddress } from '~/types'
import { sortChainIds } from '~/utils'
import { cn } from '~/utils/tailwind-utils'

const iconVariants = cva(
  'rounded bg-white dark:bg-gray-800 ring-1 ring-white dark:ring-[#090909]',
  {
    variants: {
      size: {
        xs: 'h-3 w-3',
        sm: 'h-3.5 w-3.5',
        md: 'h-[1.125rem] w-[1.125rem]',
        lg: 'h-6 w-6',
        xl: 'h-12 w-12 rounded-lg',
      },
    },
    defaultVariants: {
      size: 'md',
    },
  },
)
const textVariants = cva('', {
  variants: {
    textColor: {
      gray: 'text-gray-500 dark:text-gray-400',
      // white is used on tooltips which aren't affected by dark mode
      white: 'text-white',
      black: 'text-black dark:text-white',
      none: '',
    },
  },
  defaultVariants: {
    textColor: 'black',
  },
})

type ChainLogoProps = VariantProps<typeof iconVariants> &
  VariantProps<typeof textVariants> & {
    chainId?: SupportedChainId
    chainIds?: SupportedChainId[]
    className?: string
    withLabel?: boolean
    expandable?: boolean
    getExpandableLink?: (
      address: IAddress,
      chainId: SupportedChainId,
    ) => string | undefined
    expandableLinkNewTab?: boolean
    accountAddress?: IAddress
    limit?: number
  }
const ChainLogo = ({
  chainId,
  chainIds = [],
  size,
  textColor,
  withLabel = false,
  expandable = false,
  getExpandableLink,
  expandableLinkNewTab = true,
  accountAddress,
  limit = 3,
}: ChainLogoProps) => {
  if (chainId && chainIds.length) {
    //eslint-disable-next-line
    console.error(
      'Please use only a singular chainId or a chainId array, not both.',
    )
  }
  if (chainId) {
    const chain = CHAIN_INFO[chainId]
    return (
      <div className="flex items-center space-x-1.5">
        <Image
          src={chain?.logoUrl}
          alt={`${chain?.label} logo`}
          width={28}
          height={28}
          className={cn(iconVariants({ size }))}
        />
        {withLabel && (
          <div
            className={cn(
              `text-${size === 'sm' ? 'sm' : 'md'}`,
              textVariants({ textColor }),
            )}
          >
            {chain?.label}
          </div>
        )}
      </div>
    )
  }

  const sortedChainIds = sortChainIds(chainIds)

  return (
    <div
      className={cn('flex flex-shrink-0 flex-row items-center space-x-1', {
        'group hover:space-x-2': expandable,
      })}
    >
      <div
        className={cn('flex items-center -space-x-1.5 transition-all', {
          'group-hover:space-x-0.5': expandable,
        })}
      >
        {(expandable ? sortedChainIds : sortedChainIds.slice(0, limit)).map(
          (chainId, index) => {
            const chain = CHAIN_INFO[chainId]
            const image = (
              <Image
                src={chain.logoUrl}
                alt={`${chain.label} logo`}
                width={18}
                height={18}
                className={cn(iconVariants({ size }))}
              />
            )

            if (accountAddress && expandable && getExpandableLink) {
              return (
                <Tooltip
                  content={`View on ${CHAIN_INFO[chainId].label}`}
                  key={index}
                  zIndex={chainIds.length - index}
                >
                  <SplitsLink
                    path={getExpandableLink(accountAddress, chainId)}
                    newTab={expandableLinkNewTab}
                  >
                    <div
                      style={{
                        zIndex: chainIds.length - index,
                      }}
                      key={index}
                    >
                      {image}
                    </div>
                  </SplitsLink>
                </Tooltip>
              )
            }

            return (
              <div
                style={{
                  zIndex: chainIds.length - index,
                }}
                key={index}
              >
                <Tooltip content={<div>{chain.label}</div>}>{image}</Tooltip>
              </div>
            )
          },
        )}
      </div>
      {chainIds.length > limit && !expandable && (
        <Tooltip
          content={
            <div>
              {sortedChainIds.slice(limit).map((id) => {
                const chain = CHAIN_INFO[id]
                return <div key={id}>{chain.label}</div>
              })}
            </div>
          }
        >
          <div className="text-xs">+{chainIds.length - limit}</div>
        </Tooltip>
      )}
    </div>
  )
}

export default ChainLogo
