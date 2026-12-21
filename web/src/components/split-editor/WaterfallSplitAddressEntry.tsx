import React from 'react'

import {
  useWatch,
  Control,
  UseFormSetValue,
  UseFormSetError,
  FieldValues,
  Path,
} from 'react-hook-form'

import SplitRecipientInput from '~/components/inputs/custom/SplitRecipientInput'
import { useAppSelector } from '~/hooks/redux'
import { validateAddress } from '~/hooks/useENS'
import { SplitForm } from '~/hooks/useSplitAction'
import { selectWeb3Chain } from '~/store/splitsSlice'

export type WaterfallFormTranche = {
  size?: number
  recipients: SplitForm['recipients']
  distributionFee: number
  controller: string
}

export type WaterfallForm = FieldValues & {
  token: string
  tranches: WaterfallFormTranche[]
}

const WaterfallSplitAddressEntry = ({
  trancheIndex,
  index,
  control,
  remove,
  setValue,
  setError,
}: {
  trancheIndex: number
  index: number
  control: Control<WaterfallForm>
  remove: (index?: number | number[]) => void
  setValue: UseFormSetValue<WaterfallForm>
  setError: UseFormSetError<WaterfallForm>
}): JSX.Element => {
  const chain = useAppSelector(selectWeb3Chain)
  const recipients = useWatch({
    control,
    name: `tranches.${trancheIndex}.recipients` as Path<WaterfallForm>,
  })
  const otherRecipients = [
    ...recipients.slice(0, index),
    ...recipients.slice(index + 1),
  ]

  return (
    <SplitRecipientInput
      control={control}
      addressInputName={
        `tranches.${trancheIndex}.recipients.${index}.address` as Path<WaterfallForm>
      }
      percentageInputName={
        `tranches.${trancheIndex}.recipients.${index}.ownership` as Path<WaterfallForm>
      }
      setValue={setValue}
      setError={setError}
      validateAddress={validateAddress(chain?.id, otherRecipients)}
      onRemoveClick={() => remove(index)}
      decimalScale={1}
    />
  )
}

export default WaterfallSplitAddressEntry
