import React from 'react'

import { ChevronDownIcon, ChevronUpIcon } from 'lucide-react'

import styles from '~/styles/components/contract-detail/ViewMoreButton.module.scss'

const ViewMoreButton = ({
  children,
  onClick,
  isExpanded = false,
}: {
  children: JSX.Element | string
  onClick: () => void
  isExpanded?: boolean
}) => {
  return (
    <button onClick={onClick} className={styles['button']}>
      {children}
      {isExpanded ? <ChevronUpIcon /> : <ChevronDownIcon />}
    </button>
  )
}

export default ViewMoreButton
