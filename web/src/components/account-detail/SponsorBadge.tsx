import React from 'react'

import Pill from '~/components/Pill'
import Tooltip from '~/components/Tooltip'
import { ILiquidSplit, ISplit } from '~/types'
import { roundToDecimals } from '~/utils/numbers'
import { getSplitSponsorshipPercentage } from '~/utils/splits'
const SponsorBadge = ({
  split,
}: {
  split: ISplit | ILiquidSplit
}): JSX.Element => {
  const sponsorshipPercentage = getSplitSponsorshipPercentage(split)
  return (
    <Tooltip content="Official Protocol Sponsor" position="bottom" delay={0}>
      <Pill variant="sponsor">
        <>Sponsor {roundToDecimals(sponsorshipPercentage, 2)}%</>
      </Pill>
    </Tooltip>
  )
}

export default SponsorBadge
