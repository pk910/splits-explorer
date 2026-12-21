import React from 'react'

import { get } from 'lodash'
import {
  Control,
  Controller,
  FieldValues,
  Path,
  useFormState,
  useWatch,
} from 'react-hook-form'
import { NumericFormat } from 'react-number-format'

import TokenUSDApproximation from '~/components/TokenUSDApproximation'
import Input, { InputMessage } from '~/components/inputs/Input'
import { SupportedChainId } from '~/constants/chains'
import { useAppSelector } from '~/hooks/redux'
import { selectWeb3Chain } from '~/store/splitsSlice'
import { roundToDecimals } from '~/utils/numbers'

//Note: suffix is a prop of the third-party NumberFormat library,
//      unit is a prop for our own base Input. We probably don't
//      need to allow both and suffix is likely obselete
const NumberInput = <FormType extends FieldValues>({
  control,
  inputName,
  placeholder,
  decimalScale,
  minVal,
  maxVal,
  suffix,
  prefix,
  unit,
  token,
  chainId: chainIdOverride,
  onClearInput,
  onChange,
  autoFocus,
  secondaryDisplay,
  handleFocus,
  showUSDAmount = true,
  isLoading,
  backgroundShadow = true,
  focusRing = true,
  rounded = true,
  messagePositionClassName,
  className,
  unitClassName,
}: {
  control: Control<FormType>
  inputName: Path<FormType>
  placeholder: string
  decimalScale?: number
  minVal?: number
  maxVal?: number
  suffix?: string
  prefix?: string
  unit?: string
  token?: string
  chainId?: SupportedChainId
  onClearInput?: () => void
  onChange?: (value?: number) => void
  autoFocus?: boolean
  secondaryDisplay?: (value: number) => JSX.Element
  handleFocus?: () => void
  showUSDAmount?: boolean
  isLoading?: boolean
  backgroundShadow?: boolean
  focusRing?: boolean
  rounded?: boolean
  messagePositionClassName?: string
  className?: string
  unitClassName?: string
}): JSX.Element => {
  const chain = useAppSelector(selectWeb3Chain)
  const chainId = chainIdOverride ?? chain?.id

  const inputVal = useWatch({
    control,
    name: inputName,
  })
  const { errors } = useFormState({
    control,
  })

  const fieldError = get(errors, inputName)

  return (
    <div className="relative">
      <Controller
        render={({ field }) => (
          // TODO: should we just treat it as a string input instead? And convert to a number when necessary?

          <NumericFormat
            onFocus={handleFocus}
            type="text"
            customInput={Input}
            onValueChange={(values) => {
              field.onChange(values.floatValue)
              if (onChange) {
                onChange(values.floatValue)
              }
            }}
            onBlur={() => {
              field.onBlur()
            }}
            prefix={prefix}
            focusRing={focusRing}
            backgroundShadow={backgroundShadow}
            className={className}
            unitClassName={unitClassName}
            rounded={rounded}
            decimalScale={decimalScale}
            suffix={suffix}
            unit={unit}
            placeholder={placeholder}
            value={field.value}
            autoFocus={autoFocus}
            onClearInput={onClearInput}
            isLoading={isLoading}
            secondaryDisplay={
              <div className="shrink-0">
                {secondaryDisplay && secondaryDisplay(field.value)}
                {showUSDAmount && token && chainId ? (
                  <TokenUSDApproximation
                    value={inputVal}
                    token={token}
                    chainId={chainId}
                    className="pointer-events-none select-none pr-2"
                  />
                ) : (
                  <></>
                )}
              </div>
            }
          />
        )}
        name={inputName}
        control={control}
        rules={{
          required: {
            value: true,
            message: 'Required',
          },
          ...(maxVal
            ? {
                max: {
                  value: maxVal,
                  message: `${roundToDecimals(maxVal, 5)} max`,
                },
              }
            : {}),
          ...(minVal
            ? {
                min: {
                  value: minVal,
                  message: `${roundToDecimals(minVal, 5)} min`,
                },
              }
            : minVal === 0
              ? {
                  min: {
                    value: 0,
                    message: 'Required',
                  },
                }
              : {}),
        }}
      />
      {fieldError?.message && (
        <InputMessage
          isError
          message={fieldError?.message as string}
          positionClassName={messagePositionClassName}
        />
      )}
    </div>
  )
}

export default NumberInput
