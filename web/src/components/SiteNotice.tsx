import React from 'react'

import Link from '~/components/Link'
import { REPOSITORY_URL } from '~/config'
import { cn } from '~/utils/tailwind-utils'

// Says whose site this is. It looks like the Splits Explorer because it is
// that code; it is not run by Splits.
const SiteNotice = ({ className }: { className?: string }): JSX.Element => (
  <p className={cn('text-xs/5 text-gray-500 dark:text-gray-400', className)}>
    This is an unofficial, self-hosted copy of the Splits Explorer. It is not
    operated by Splits.{' '}
    <Link path={REPOSITORY_URL} newTab underline>
      Source and details
    </Link>
    {' · '}
    <Link path="/status/" underline>
      Status
    </Link>
  </p>
)

export default SiteNotice
