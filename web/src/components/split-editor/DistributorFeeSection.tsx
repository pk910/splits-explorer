import React, { useEffect, useMemo } from 'react'

import {
  Control,
  FieldValues,
  Path,
  PathValue,
  UseFormSetValue,
  useWatch,
} from 'react-hook-form'
import { usePrevious } from 'react-use'

import NumberSelectInput from '~/components/inputs/NumberSelectInput'
import { MAX_DISTRIBUTOR_FEE, MIN_DISTRIBUTOR_FEE } from '~/constants/splits'
import { useAppSelector } from '~/hooks/redux'
import { selectWeb3Chain } from '~/store/splitsSlice'
import { getDefaultDistributionFee } from '~/utils/splits'

const DistributorFeeSection = <FormType extends FieldValues>({
  control,
  numRecipients,
  inputName,
  setValue,
  className,
}: {
  numRecipients: number
  control: Control<FormType>
  inputName: Path<FormType>
  setValue: UseFormSetValue<FormType>
  className?: string
}): JSX.Element => {
  const chain = useAppSelector(selectWeb3Chain)

  const currentDistributionFee = useWatch({ control, name: inputName })

  const defaultDistributionFee = getDefaultDistributionFee(
    chain?.id,
    numRecipients,
  )

  const previousDefaultDistributionFee = usePrevious(defaultDistributionFee)

  useEffect(() => {
    if (currentDistributionFee === previousDefaultDistributionFee) {
      setValue(
        inputName,
        defaultDistributionFee as PathValue<FormType, Path<FormType>>,
      )
    }
  }, [
    currentDistributionFee,
    defaultDistributionFee,
    inputName,
    previousDefaultDistributionFee,
    setValue,
  ])

  const options = useMemo(() => {
    return [
      {
        value: defaultDistributionFee,

        display: () => (
          <div className="flex flex-grow justify-between">
            <span>On</span>
            <span className="flex-grow text-right opacity-50">
              {defaultDistributionFee}% bounty
            </span>
          </div>
        ),
      },
      {
        value: 0,

        display: () => (
          <div className="flex flex-grow justify-between">
            <span>Off</span>
            <span className="opacity-50">No bounty</span>
          </div>
        ),
      },
    ]
  }, [defaultDistributionFee])

  return (
    <NumberSelectInput
      control={control}
      inputName={inputName}
      defaultVal={defaultDistributionFee}
      setValue={setValue}
      className={className}
      options={options}
      placeholder={'Enter bounty %'}
      decimalScale={4}
      suffix={`%`}
      minVal={MIN_DISTRIBUTOR_FEE}
      maxVal={MAX_DISTRIBUTOR_FEE}
      hideSelectedValue={false}
    />
  )
}

export default DistributorFeeSection
