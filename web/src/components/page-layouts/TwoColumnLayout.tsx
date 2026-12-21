import React from 'react'

const TwoColumnLayout = ({
  header,
  title,
  leftColumn,
  rightColumn,
  hideOnMobile = false,
}: {
  header?: JSX.Element
  title?: JSX.Element
  leftColumn: JSX.Element
  rightColumn: JSX.Element
  hideOnMobile?: boolean
}): JSX.Element => {
  return (
    <>
      {header}
      <div className="mt-3 lg:mt-6 2xl:mt-10">
        <div className="grid items-start gap-8 lg:grid-cols-5">
          {title && <div className="lg:col-span-5">{title}</div>}
          <div className="order-2 space-y-6 lg:order-1 lg:col-span-3 lg:space-y-12">
            {leftColumn}
          </div>
          <div
            className={`top-4 order-1 space-y-6 lg:order-2 lg:col-span-2 lg:space-y-12 ${
              hideOnMobile && `hidden lg:flex`
            }`}
          >
            {rightColumn}
          </div>
        </div>
      </div>
    </>
  )
}

export default TwoColumnLayout
