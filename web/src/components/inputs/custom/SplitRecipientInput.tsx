import React from 'react'

import { MinusIcon } from 'lucide-react'
import {
  Control,
  UseFormSetValue,
  UseFormSetError,
  FieldValues,
  Path,
} from 'react-hook-form'

import AddressInput from '~/components/inputs/AddressInput'
import NumberInput from '~/components/inputs/NumberInput'
import Button from '~/components/ui/button'
import {
  LIQUID_RECIPIENT_MAX_DECIMALS,
  MAX_LIQUID_SPLIT_OWNERSHIP,
  MAX_SPLIT_OWNERSHIP,
  MIN_LIQUID_SPLIT_OWNERSHIP,
  MIN_SPLIT_OWNERSHIP,
} from '~/constants/splits'

const SplitRecipientInput = <FormType extends FieldValues>({
  control,
  addressInputName,
  percentageInputName,
  setValue,
  setError,
  decimalScale,
  validateAddress,
  onRemoveClick,
}: {
  control: Control<FormType>
  setValue: UseFormSetValue<FormType>
  setError: UseFormSetError<FormType>
  decimalScale?: number
  validateAddress?: (address: string) => boolean | string
  addressInputName: Path<FormType>
  percentageInputName: Path<FormType>
  onRemoveClick?: () => void
}): JSX.Element => {
  return (
    <div
      className={
        'SplitAddressEntry flex items-stretch gap-1 bg-gray-50 text-base md:text-sm dark:bg-gray-900'
      }
    >
      <AddressInput
        control={control}
        inputName={addressInputName}
        setValue={setValue}
        setError={setError}
        placeholder={'Enter address or ENS...'}
        validationFunc={validateAddress}
        addressDisplayClassName="text-black dark:text-white"
      />
      <div className="w-1/3">
        <NumberInput
          inputName={percentageInputName}
          control={control}
          maxVal={
            decimalScale === LIQUID_RECIPIENT_MAX_DECIMALS
              ? MAX_LIQUID_SPLIT_OWNERSHIP
              : MAX_SPLIT_OWNERSHIP
          }
          minVal={
            decimalScale === LIQUID_RECIPIENT_MAX_DECIMALS
              ? MIN_LIQUID_SPLIT_OWNERSHIP
              : MIN_SPLIT_OWNERSHIP
          }
          decimalScale={decimalScale}
          placeholder={decimalScale === 1 ? '0.0%' : '0.00%'}
          suffix="%"
        />
      </div>
      <Button
        onClick={onRemoveClick}
        variant="tertiary"
        className="InputButton rounded-none"
      >
        <Button asChild circle size="xs" variant="gray">
          <MinusIcon />
        </Button>
      </Button>
    </div>
  )
}

export default SplitRecipientInput
