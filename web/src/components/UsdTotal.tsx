import React from 'react'

import { displayCurrency } from '~/utils/display'
import { TokenValue, unpricedNote } from '~/utils/pricing'

// A total at the head of a card: the dollar figure on one line and, small
// under it, how many tokens it leaves out for want of a price. Neither
// line wraps.
const UsdTotal = ({ total }: { total: TokenValue }): JSX.Element => {
  const note = unpricedNote(total)
  return (
    <div className="text-right">
      <div className="whitespace-nowrap">{displayCurrency(total.value)}</div>
      {note && (
        <div className="whitespace-nowrap text-xs font-normal text-gray-500 dark:text-gray-400">
          {note}
        </div>
      )}
    </div>
  )
}

export default UsdTotal
