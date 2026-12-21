import React from 'react'

import {
  Control,
  UseFormSetValue,
  UseFormSetError,
  useWatch,
  FieldValues,
  Path,
} from 'react-hook-form'

import SplitRecipientInput from '~/components/inputs/custom/SplitRecipientInput'
import { useAppSelector } from '~/hooks/redux'
import { validateAddress } from '~/hooks/useENS'
import { selectWeb3Chain } from '~/store/splitsSlice'

const SplitAddressEntry = <FormType extends FieldValues>({
  index,
  control,
  decimalScale,
  remove,
  setValue,
  setError,
}: {
  index: number
  control: Control<FormType>
  decimalScale: number
  remove: (index?: number | number[]) => void
  setValue: UseFormSetValue<FormType>
  setError: UseFormSetError<FormType>
}): JSX.Element => {
  const chain = useAppSelector(selectWeb3Chain)
  const recipients = useWatch({
    control,
    name: 'recipients' as Path<FormType>,
  })
  const otherRecipients = [
    ...recipients.slice(0, index),
    ...recipients.slice(index + 1),
  ]

  return (
    <SplitRecipientInput
      control={control}
      addressInputName={`recipients.${index}.address` as Path<FormType>}
      percentageInputName={`recipients.${index}.ownership` as Path<FormType>}
      setValue={setValue}
      setError={setError}
      onRemoveClick={() => remove(index)}
      decimalScale={decimalScale}
      validateAddress={validateAddress(chain?.id, otherRecipients)}
    />
  )
}

export default SplitAddressEntry
