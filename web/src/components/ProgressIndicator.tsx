import React from 'react'

const ProgressIndicator = ({
  percentFilled,
  size,
  color,
  className,
}: {
  percentFilled: number
  size?: number
  color?: string
  className?: string
}): JSX.Element => {
  const _size = size ?? 20
  const _center = _size / 2
  const _r = _size / 4
  const _c = 2 * Math.PI * _r
  return (
    <div
      className={`rounded-full bg-gray-200 dark:bg-gray-700 ${
        color ??
        `text-gray-300 ring-gray-300 dark:text-gray-600 dark:ring-gray-600`
      } ${className}`}
    >
      <svg height={_size} width={_size} viewBox={`0 0 ${_size} ${_size}`}>
        <circle r={_center} cx={_center} cy={_center} fill="transparent" />
        <circle
          r={_r}
          cx={_center}
          cy={_center}
          fill="transparent"
          stroke="currentColor"
          strokeWidth={_center}
          strokeDasharray={`calc(${percentFilled} * ${_c} / 100) ${_c}`}
          transform={`rotate(-90) translate(-${_size})`}
        />
      </svg>
    </div>
  )
}

export default ProgressIndicator
