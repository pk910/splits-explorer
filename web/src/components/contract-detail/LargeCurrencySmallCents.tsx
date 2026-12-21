import React from 'react'

import styles from '~/styles/components/contract-detail/LargeCurrencySmallCents.module.scss'
import { displayCurrency } from '~/utils/display'

const LargeCurrencySmallCents = ({
  amount,
  percent = 40,
  align = 'right',
}: {
  amount: number
  percent?: number
  align?: 'right' | 'left' | 'center'
}) => {
  const display = displayCurrency(amount)
  const [amountDollars, amountCents] = display.split('.')
  return (
    <div
      className={styles['large-currency-wrap']}
      style={{
        justifyContent:
          align === 'right'
            ? 'flex-end'
            : align === 'left'
              ? 'flex-start'
              : align,
      }}
    >
      <div>{amountDollars}</div>
      <div
        className={styles.cents}
        style={{
          top: `${(100 - percent) / 100}em`,
          fontSize: `${percent / 100}em`,
        }}
      >
        .{amountCents}
      </div>
    </div>
  )
}

export default LargeCurrencySmallCents
