import React from 'react'

import { cn } from '~/utils/tailwind-utils'

const OneColumnLayout = ({
  header,
  narrow = false,
  children,
}: {
  header?: JSX.Element
  narrow?: boolean
  children: JSX.Element
}): JSX.Element => {
  return (
    <>
      {header}
      <div
        className={cn(`mt-8 md:mt-16`, {
          'lg:max-w-xl': narrow,
        })}
      >
        {children}
      </div>
    </>
  )
}

export default OneColumnLayout
