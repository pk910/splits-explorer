import React, { useEffect, useState } from 'react'

import Tooltip from '~/components/Tooltip'
import { displayPercentage } from '~/utils/display'
import { roundToDecimals } from '~/utils/numbers'

const VestingGraph = ({
  startTime,
  vestingPeriod,
  claimedPercent,
}: {
  startTime: number
  vestingPeriod: number
  claimedPercent: number
}): JSX.Element => {
  const [vestedPercent, setVestedPercent] = useState(
    getVestedPercent(startTime, vestingPeriod, claimedPercent),
  )
  const unvestedPercent = 100 - (vestedPercent + claimedPercent)

  const endTime = (startTime + vestingPeriod) * 1000 // need it in ms
  const formattedEndTime = new Date(endTime).toLocaleDateString(undefined, {
    year: 'numeric',
    month: 'short',
    day: 'numeric',
  })

  useEffect(() => {
    setVestedPercent(getVestedPercent(startTime, vestingPeriod, claimedPercent))

    // Update the graph every minute
    const interval = setInterval(() => {
      setVestedPercent(
        getVestedPercent(startTime, vestingPeriod, claimedPercent),
      )
    }, 1000 * 60)

    return () => clearInterval(interval)
  }, [claimedPercent, startTime, vestingPeriod])

  return (
    <Tooltip
      content={
        <div className="space-y-2 text-xs">
          <div className="border-b border-gray-700 pb-1">
            Fully vested on {formattedEndTime}
          </div>
          <VestingGraphTooltipItem
            color={'bg-gray-200 dark:bg-gray-700'}
            label={'Unvested'}
            value={unvestedPercent}
          />
          <VestingGraphTooltipItem
            color={'bg-blue-400 dark:bg-blue-600'}
            label={'Vested'}
            value={vestedPercent}
          />
          <VestingGraphTooltipItem
            color={'bg-green-400 dark:bg-green-600'}
            label={'Released'}
            value={claimedPercent}
          />
        </div>
      }
      delay={0}
    >
      <div className={'flex w-36 overflow-hidden rounded-sm'}>
        <div
          style={{ width: `${claimedPercent}%` }}
          className={'h-2 bg-green-400 dark:bg-green-600'}
        ></div>
        <div
          style={{ width: `${vestedPercent}%` }}
          className={'h-2 bg-blue-400 dark:bg-blue-600'}
        ></div>
        <div
          style={{ width: `${unvestedPercent}%` }}
          className={'h-2 bg-gray-200 dark:bg-gray-700'}
        ></div>
      </div>
    </Tooltip>
  )
}

const getVestedPercent: (arg0: number, arg1: number, arg2: number) => number = (
  startTime,
  vestingPeriod,
  claimedPercent,
) => {
  return roundToDecimals(
    Math.min(((Date.now() / 1000 - startTime) / vestingPeriod) * 100, 100) -
      claimedPercent,
    2,
  )
}

const VestingGraphTooltipItem = ({
  color,
  label,
  value,
}: {
  color: string
  label: string
  value: number
}) => {
  return (
    <div className="flex items-center space-x-2">
      <div className={`h-2.5 w-2.5 rounded-full ${color}`} />
      <div className="flex-grow pr-2 text-left">{label}</div>
      <div className="text-right">{displayPercentage(value * 10000, 2)}</div>
    </div>
  )
}

export default VestingGraph
