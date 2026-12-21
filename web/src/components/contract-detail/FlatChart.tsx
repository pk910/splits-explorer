import React from 'react'

import styles from '~/styles/components/contract-detail/FlatChart.module.scss'
import { cn } from '~/utils/tailwind-utils'

//duplicating this because not sure where to put it
export type FlatChartData = {
  label: string
  value: number
}

// Lerp is short for linear interpolation
// using it hear to gradually shift the
// rgb values for the green in the flat chart
//
// There is probably an actual color library
// that does this better
const lerp = (x: number, y: number, a: number): number => x * (1 - a) + y * a
const descendColor = (distance: number, maxDistance: number): number[] => {
  //TODO: move this constant somewhere else
  const rgb = [34, 197, 94]
  return [
    lerp(rgb[0], 200, distance / maxDistance),
    lerp(rgb[1], 255, distance / maxDistance),
    lerp(rgb[2], 150, distance / maxDistance),
    1 - distance / 1000,
  ]
}
const FlatChart = ({
  ownershipData = [],
  className = '',
  totalOwnership = 1_000_000,
}: {
  ownershipData?: FlatChartData[]
  className?: string
  totalOwnership?: number
}) => {
  return (
    <div className={cn(styles.wrap, className)}>
      {ownershipData.map(({ label, value }, i) => {
        const color = descendColor(i, ownershipData.length)
        return (
          <div
            className={cn(styles.line, {
              '!border-r-0': ownershipData.length > 100,
            })}
            key={label}
            style={{
              width: `${(100 * value) / totalOwnership}%`,
              backgroundColor: `rgba(${color.join(',')})`,
              filter: `hue-rotate(${(-1 * i) / 4 - 5 * (i % 3)}deg)`,
            }}
          ></div>
        )
      })}
    </div>
  )
}
export default FlatChart
