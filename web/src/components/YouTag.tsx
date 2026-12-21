import React from 'react'

const YouTag = ({ classes }: { classes?: string }): JSX.Element => {
  return (
    <div
      className={`flex-shrink-0 rounded-lg bg-blue-100/50 px-2 py-px text-blue-500 dark:bg-blue-900/50 ${
        classes ? classes : ''
      }`}
    >
      You
    </div>
  )
}

export default YouTag
