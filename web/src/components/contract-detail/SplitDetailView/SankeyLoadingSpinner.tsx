import React from 'react'

import LoadingSpinner from '~/components/LoadingSpinner'
import { getSankeyContainerHeight } from '~/components/contract-detail/SplitDetailView/SankeyRecipients'
import styles from '~/styles/components/contract-detail/SplitDetailView.module.scss'

const SankeyLoadingSpinner = () => {
  return (
    <div className={styles['sankey-recipients-wrap']}>
      <div
        className={styles['sankey-diagram']}
        style={{
          height: `${getSankeyContainerHeight(0)}rem `,
        }}
      ></div>
      <div
        className={styles['contract-recipients-wrap']}
        style={{
          height: `${getSankeyContainerHeight(0)}rem `,
        }}
      >
        <div
          className={styles['recipient-card-share-placement']}
          style={{
            flex: `0 0 100%`,
            height: `100%`,
          }}
        >
          <LoadingSpinner />
        </div>
      </div>
    </div>
  )
}

export default SankeyLoadingSpinner
