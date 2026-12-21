import React from 'react'

const Header = ({ title }: { title?: string }): JSX.Element => {
  return (
    <div className="flex items-center justify-between gap-3 px-3 py-4 text-sm lg:px-6">
      {title}
    </div>
  )
}

export default Header
