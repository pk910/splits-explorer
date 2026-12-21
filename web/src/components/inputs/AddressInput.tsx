import React, { useCallback, useEffect, useState } from 'react'

import { LockClosedIcon } from '@heroicons/react/20/solid'
import {
  Control,
  Controller,
  FieldValues,
  Path,
  PathValue,
  useController,
  UseFormSetError,
  UseFormSetValue,
  useWatch,
} from 'react-hook-form'
import { isAddress } from 'viem'

import SplitsAvatar from '~/components/SplitsAvatar'
import Input from '~/components/inputs/Input'
import { hasENSDomain } from '~/hooks/useENS'
import { useENSLookup } from '~/hooks/useENSLookup'
import { IAddress } from '~/types'
import { isContract, shortenAddress, shortenENS } from '~/utils/addresses'
import { cn } from '~/utils/tailwind-utils'

type OnENSValidityChange = (
  options: { valid: true; ens: string } | { valid: false; ens?: never },
) => void

const AddressInput = <FormType extends FieldValues>({
  control,
  inputName,
  placeholder,
  setValue,
  setError,
  validationFunc = () => true,
  onClearInput,
  autoFocus,
  isDisabled = false,
  validAddressDisplay,
  addressDisplayClassName,
  showAvatar = true,
  addressBookVariant = false,
  backgroundShadow = true,
  focusRing = true,
  rounded = true,
  className,
  onENSValidityChange,
  onlyEOA = false,
}: {
  control: Control<FormType>
  inputName: Path<FormType>
  placeholder: string
  setValue: UseFormSetValue<FormType>
  setError: UseFormSetError<FormType>
  validationFunc?: (
    address: string,
  ) => (boolean | string) | Promise<boolean | string>
  onClearInput?: () => void
  autoFocus?: boolean
  isDisabled?: boolean
  validAddressDisplay?: (address: string) => JSX.Element
  addressDisplayClassName?: string
  showAvatar?: boolean
  addressBookVariant?: boolean
  backgroundShadow?: boolean
  focusRing?: boolean
  rounded?: boolean
  className?: string
  onENSValidityChange?: OnENSValidityChange
  onlyEOA?: boolean
}): JSX.Element => {
  const [addressEns, setAddressEns] = useState<string>()

  const inputVal = useWatch({
    control,
    name: inputName,
  })

  const { fieldState } = useController({ control, name: inputName })
  const error = fieldState.error

  const [isValidating, setIsValidating] = useState(false)

  const setContractError = useCallback(() => {
    setError(inputName, {
      type: 'address-is-contract',
      message: `Address can't be a smart contract`,
    })
  }, [inputName, setError])

  useEffect(() => {
    if (error?.message) {
      setAddressEns('')
    }
  }, [error?.message])

  useEffect(() => {
    async function validateEOA() {
      if (onlyEOA && isAddress(inputVal) && !hasENSDomain(inputVal)) {
        setIsValidating(true)
        if (await isContract(inputVal as IAddress)) {
          setContractError()
        }
        setIsValidating(false)
      }
    }
    validateEOA()
  }, [setContractError, inputName, inputVal, onlyEOA, setIsValidating])

  const onValidEns = useCallback(
    async (address: string) => {
      let shouldContinue = true

      if (onlyEOA) {
        setIsValidating(true)
        if (await isContract(address as IAddress)) {
          shouldContinue = false
          setAddressEns('')
          setContractError()
        }
        setIsValidating(false)
      }

      if (shouldContinue) {
        setAddressEns(inputVal)
        const typedAddress = address as PathValue<FormType, Path<FormType>>
        setValue(inputName, typedAddress, { shouldValidate: true })
        if (onENSValidityChange) {
          onENSValidityChange({ valid: true, ens: inputVal })
        }
      }
    },
    [
      onlyEOA,
      setContractError,
      inputVal,
      setValue,
      inputName,
      onENSValidityChange,
    ],
  )

  const onInvalidEns = useCallback(() => {
    setAddressEns('')
    setError(inputName, {
      type: 'ensFailure',
      message: `ENS not found`,
    })
    if (onENSValidityChange) {
      onENSValidityChange({ valid: false })
    }
  }, [inputName, setError, onENSValidityChange])

  const onValidAddressWithEns = useCallback(
    async (ens: string) => {
      if (ens === addressEns) return

      let shouldContinue = true

      if (onlyEOA) {
        setIsValidating(true)
        if (await isContract(inputVal as IAddress)) {
          shouldContinue = false
          setContractError()
        }
        setIsValidating(false)
      }
      if (shouldContinue) {
        setAddressEns(ens)
      }
    },
    [setContractError, addressEns, inputVal, onlyEOA],
  )

  const isLookingUpENS = useENSLookup(
    inputVal,
    onValidEns,
    onInvalidEns,
    onValidAddressWithEns,
  )

  const clearInput = useCallback(() => {
    const typedAddress = '' as PathValue<FormType, Path<FormType>>
    setValue(inputName, typedAddress, { shouldValidate: true })
    setAddressEns('')
    if (onClearInput) onClearInput()
  }, [inputName, onClearInput, setValue])

  return (
    <Controller
      control={control}
      name={inputName}
      render={({ field }) =>
        isAddress(field.value) && !error && !isValidating && !isLookingUpENS ? (
          <ValidAddressDisplay
            address={field.value}
            ens={addressEns}
            onClearInput={clearInput}
            isDisabled={isDisabled}
            validAddressDisplay={validAddressDisplay}
            className={addressDisplayClassName}
            showAvatar={showAvatar}
            // commenting this out because actually it
            // provides a smoother experience to *not*
            // see that we are resolving the ens
            // isLoading={isLookingUpENS}
            addressBookVariant={addressBookVariant}
          />
        ) : (
          <Input
            name={inputName}
            placeholder={placeholder}
            autoComplete={'off'}
            disabled={isDisabled}
            autoFocus={autoFocus}
            value={field.value}
            onChange={field.onChange}
            onBlur={field.onBlur}
            onClearInput={onClearInput}
            error={error?.message}
            messagePositionClassName={addressBookVariant ? 'left-0' : undefined}
            message={
              !isValidating && !isLookingUpENS && isAddress(inputVal)
                ? addressEns
                  ? shortenAddress(inputVal)
                  : 'Valid address'
                : undefined
            }
            isLoading={isLookingUpENS || isValidating}
            rounded={!addressBookVariant && rounded !== false}
            backgroundShadow={!addressBookVariant && backgroundShadow !== false}
            focusRing={!addressBookVariant && focusRing !== false}
            className={className}
          />
        )
      }
      rules={{
        required: {
          value: true,
          message: 'Required',
        },
        validate: validationFunc,
      }}
    />
  )
}

const ValidAddressDisplay = ({
  address,
  ens,
  onClearInput,
  validAddressDisplay,
  isDisabled = false,
  showAvatar = true,
  className,
  isLoading,
  addressBookVariant,
}: {
  address: IAddress
  ens?: string
  onClearInput: () => void
  validAddressDisplay?: (address: string) => JSX.Element
  isDisabled?: boolean
  className?: string
  showAvatar?: boolean
  isLoading?: boolean
  addressBookVariant?: boolean
}): JSX.Element => {
  return (
    <Input
      name="valid-address-display"
      onClearInput={isDisabled ? undefined : onClearInput}
      secondaryDisplay={
        isDisabled && !addressBookVariant ? (
          <LockClosedIcon className="mr-3 h-3 w-3 flex-shrink-0 opacity-25" />
        ) : undefined
      }
      disabled={isDisabled}
      isLoading={isLoading}
      message={
        isAddress(address)
          ? ens
            ? shortenAddress(address)
            : 'Valid address'
          : undefined
      }
      prefix={
        showAvatar ? (
          <SplitsAvatar
            address={address}
            size={addressBookVariant ? 34 : 18}
            className={'flex-shrink-0'}
            ensName={ens}
          />
        ) : undefined
      }
      asComponent={() => (
        <div
          className={cn(
            'Input relative flex items-center space-x-2 bg-transparent transition',
            {
              'bg-gray-50 ring-blue-500 focus-within:ring-2 dark:bg-gray-900':
                !addressBookVariant,
              'p-3': !addressBookVariant && !showAvatar,
              'py-3': !addressBookVariant && showAvatar,
              'px-3 pb-4 pt-2 text-base font-medium': addressBookVariant,
              'cursor-not-allowed text-opacity-50': isDisabled,
            },
          )}
        >
          {validAddressDisplay ? (
            validAddressDisplay(address)
          ) : (
            <div className={cn('truncate', className)}>
              {ens ? shortenENS(ens) : shortenAddress(address)}
            </div>
          )}
        </div>
      )}
      backgroundShadow={!addressBookVariant}
      focusRing={!addressBookVariant}
      prefixPadding={!addressBookVariant}
      messagePositionClassName={
        !addressBookVariant && showAvatar ? 'left-0' : undefined
      }
      messageClassName="text-sm"
    />
  )
}

export default AddressInput
