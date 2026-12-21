import React, { useEffect, useRef } from 'react'

import gsap from 'gsap'

const CountUpNumber = ({
  number,
  prefix = '$',
  hasDecimal = true,
}: {
  number: number
  prefix?: string
  hasDecimal?: boolean
}) => {
  const ref = useRef<HTMLSpanElement>(null)

  useEffect(() => {
    const currentNumber = { raw: 0 }
    gsap.to(currentNumber, {
      raw: +number,
      onUpdate: function () {
        const n = hasDecimal
          ? Math.trunc(100 * currentNumber.raw) / 100
          : Math.trunc(currentNumber.raw)
        if (ref.current) {
          ref.current.innerHTML = `${prefix}${n.toLocaleString('en-US', {
            minimumFractionDigits: hasDecimal ? 2 : 0,
            maximumFractionDigits: 2,
          })}`
        }
      },
    })
  }, [number, hasDecimal, prefix])
  return <span ref={ref}>0</span>
}
export default CountUpNumber
