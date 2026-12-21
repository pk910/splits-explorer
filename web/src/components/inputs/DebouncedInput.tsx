import React, { ComponentProps, useEffect, useState } from 'react'

import Input from '~/components/inputs/Input'

function DebouncedInput({
  value: initialValue,
  onChange,
  debounce = 10,
  ...props
}: {
  value: string
  onChange: (value: string) => void
  debounce?: number
} & Omit<ComponentProps<typeof Input>, 'onChange' | 'prefix'>) {
  const [value, setValue] = useState(initialValue)

  useEffect(() => {
    setValue(initialValue)
  }, [initialValue])

  useEffect(() => {
    const timeout = setTimeout(() => {
      onChange(value)
    }, debounce)

    return () => clearTimeout(timeout)
  }, [debounce, onChange, value])

  return (
    <Input
      {...props}
      value={value}
      onChange={(e) => setValue(e.target.value)}
    />
  )
}

export default DebouncedInput
