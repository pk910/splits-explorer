import React from 'react'

import {
  Control,
  UseFormSetValue,
  UseFormSetError,
  Path,
  FieldValues,
} from 'react-hook-form'

import SplitsAvatar from '~/components/SplitsAvatar'
import AddressSelectInput from '~/components/inputs/AddressSelectInput'
import { ADDRESS_ZERO } from '~/constants/addresses'
import { useAppSelector } from '~/hooks/redux'
import { useDisplayName } from '~/hooks/useENS'
import { selectWeb3ConnectedAddress } from '~/store/splitsSlice'
import { IAddress } from '~/types'

export const ControllerSelector = <FormType extends FieldValues>({
  control,
  inputName,
  setValue,
  setError,
  className,
  emptyText = 'None (immutable)',
}: {
  control: Control<FormType>
  inputName: Path<FormType>
  setValue: UseFormSetValue<FormType>
  setError: UseFormSetError<FormType>
  className?: string
  // Shown while nothing is chosen.
  emptyText?: string
}): JSX.Element => {
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)

  return (
    <AddressSelectInput
      control={control}
      inputName={inputName}
      options={[
        {
          value: ADDRESS_ZERO,

          display: () => <div>None (immutable)</div>,
        },
        ...(connectedAddress
          ? [
              {
                value: connectedAddress,
                display: () => (
                  <AddressSelectOption address={connectedAddress} isYou />
                ),
              },
            ]
          : []),
      ]}
      emptyText={emptyText}
      setValue={setValue}
      setError={setError}
      className={className}
      clearAddressDefaultValue={ADDRESS_ZERO}
    />
  )
}

const AddressSelectOption = ({
  address,
  isYou = false,
}: {
  address: IAddress
  isYou?: boolean
}) => {
  const accountDisplayName = useDisplayName(address)
  return (
    <div className="flex w-full flex-grow items-center space-x-2">
      <SplitsAvatar address={address} size={18} className={'flex-shrink-0'} />
      <div className={'flex truncate'}>{accountDisplayName}</div>
      {isYou && (
        <div className="flex-shrink-0 rounded-lg bg-blue-100/50 px-2 text-[80%] text-blue-500 dark:bg-blue-900/50">
          You
        </div>
      )}
    </div>
  )
}
