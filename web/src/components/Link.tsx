import React, { forwardRef } from 'react'

import Link from 'next/link'
import { useSearchParams } from 'next/navigation'

import {
  updateQueryStringParameter,
  getNavigationUriParam,
} from '~/utils/devices'
import { cn } from '~/utils/tailwind-utils'

interface ISplitsLink extends React.HTMLAttributes<HTMLAnchorElement> {
  children: React.ReactNode
  path?: string
  newTab?: boolean
  className?: string
  chainId?: number
  underline?: boolean
}

const SplitsLink = forwardRef<HTMLAnchorElement, ISplitsLink>(
  (
    { path, children, newTab, className, chainId, underline = false, onClick },
    ref,
  ) => {
    const searchParams = useSearchParams()
    const chainIdParam = searchParams?.get('chainId')

    if (!path) {
      return <>{children}</>
    }

    let href = path
    if (path.includes('/accounts/') || path.includes('/new/')) {
      if (chainId) {
        href = updateQueryStringParameter(path, 'chainId', chainId.toString())
      } else {
        href = getNavigationUriParam(chainIdParam, href)
      }
    }

    return (
      // No prefetch: Next would request the page data of every link that
      // scrolls into view, which for a list of accounts is one request per
      // row before anybody clicks.
      <Link href={href} passHref={newTab} prefetch={false} legacyBehavior>
        <a
          target={newTab ? '_blank' : undefined}
          ref={ref}
          rel={newTab ? 'noopener noreferrer' : undefined}
          onClick={(e) => {
            if (onClick) onClick(e)
          }}
          className={cn(className, {
            'underline underline-offset-2': underline,
          })}
        >
          {children}
        </a>
      </Link>
    )
  },
)

SplitsLink.displayName = 'SplitsLink'

export default SplitsLink
