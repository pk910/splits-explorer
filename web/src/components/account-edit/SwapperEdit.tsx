import React, { useCallback, useEffect, useMemo, useState } from 'react'

import { XMarkIcon } from '@heroicons/react/20/solid'
import {
  Control,
  FieldArrayWithId,
  UseFieldArrayAppend,
  UseFieldArrayRemove,
  UseFormSetValue,
  useFieldArray,
  useForm,
  useWatch,
} from 'react-hook-form'
import { isAddress } from 'viem'

import {
  OracleSelector,
  PairName,
  ScaleFactorSelector,
} from '~/components/SwapperDisplay'
import AddressInput from '~/components/inputs/AddressInput'
import InputRow from '~/components/inputs/InputRow'
import TokenInput from '~/components/inputs/custom/TokenInput'
import Button from '~/components/ui/button'
import TransactionButton from '~/components/wallet/TransactionButton'
import { PERCENTAGE_SCALE } from '~/constants/splits'
import { useAppSelector } from '~/hooks/redux'
import { useUpdateSwapper } from '~/hooks/useSwapperActions'
import { selectAccount, selectWeb3ConnectedAddress } from '~/store/splitsSlice'
import { IAccount, ISwapper } from '~/types'
import { validateSwapper } from '~/utils/account'
import { DEFAULT_SCALED_OFFER_FACTOR } from '~/utils/swapper'

export default function EditSwapper({
  account,
}: {
  account: IAccount
}): JSX.Element {
  const existingSwapper = validateSwapper(
    useAppSelector((state) =>
      selectAccount(state, account.address, account.chainId),
    ),
  )
  if (!existingSwapper)
    throw new Error(`Invalid address for swapper edit: ${account.address}`)

  return (
    <div className="space-y-10 md:space-y-14">
      <TokenToBeneficiaryEdit swapper={existingSwapper} />
      <BeneficiaryEdit swapper={existingSwapper} />
      <OracleEdit swapper={existingSwapper} />
      <DefaultScaledOfferFactorEdit swapper={existingSwapper} />
      <PairOverridesEdit swapper={existingSwapper} />
    </div>
  )
}

type TokenToBeneficiaryForm = {
  tokenToBeneficiary: string
}

const TokenToBeneficiaryEdit = ({
  swapper,
}: {
  swapper: ISwapper
}): JSX.Element => {
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)
  const { updateSwapperToken, isUpdatingToken } = useUpdateSwapper(
    swapper.address,
  )

  const {
    control,
    watch,
    handleSubmit,
    setError,
    setValue,
    formState: { defaultValues, errors },
  } = useForm<TokenToBeneficiaryForm>({
    mode: 'onChange',
    defaultValues: {
      tokenToBeneficiary: swapper.tokenToBeneficiary,
    },
  })
  const tokenToBeneficiary = watch('tokenToBeneficiary')

  const onSubmit = useCallback(
    (data: TokenToBeneficiaryForm) => {
      updateSwapperToken(data.tokenToBeneficiary)
    },
    [updateSwapperToken],
  )

  return (
    <form onSubmit={handleSubmit(onSubmit)} className="space-y-2">
      <InputRow
        label="Output token"
        tooltip="Funds received will be swapped into this token"
        input={
          <TokenInput
            control={control}
            inputName={'tokenToBeneficiary'}
            setValue={setValue}
            setError={setError}
          />
        }
      />
      <div className="flex justify-end">
        <TransactionButton
          chainId={swapper.chainId}
          variant={'default'}
          isDisabled={
            !connectedAddress ||
            tokenToBeneficiary === defaultValues?.tokenToBeneficiary ||
            !!errors.tokenToBeneficiary
          }
          isLoading={isUpdatingToken}
          onClick={() => handleSubmit(onSubmit)}
          type={'submit'}
        >
          Update Token
        </TransactionButton>
      </div>
    </form>
  )
}

type BeneficiaryForm = {
  beneficiary: string
}

const BeneficiaryEdit = ({ swapper }: { swapper: ISwapper }): JSX.Element => {
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)
  const { updateSwapperBeneficiary, isUpdatingBeneficiary } = useUpdateSwapper(
    swapper.address,
  )

  const {
    control,
    watch,
    handleSubmit,
    setError,
    setValue,
    formState: { defaultValues, errors },
  } = useForm<BeneficiaryForm>({
    mode: 'onChange',
    defaultValues: {
      beneficiary: swapper.beneficiary,
    },
  })
  const beneficiary = watch('beneficiary')

  const onSubmit = useCallback(
    (data: BeneficiaryForm) => {
      updateSwapperBeneficiary(data.beneficiary)
    },
    [updateSwapperBeneficiary],
  )

  return (
    <form onSubmit={handleSubmit(onSubmit)} className="space-y-2">
      <InputRow
        label="Beneficiary"
        tooltip="Swapped tokens will be sent to this address"
        input={
          <AddressInput
            control={control}
            inputName={'beneficiary'}
            setValue={setValue}
            setError={setError}
            placeholder={'Enter address'}
          />
        }
      />
      <div className="flex justify-end">
        <TransactionButton
          chainId={swapper.chainId}
          variant={'default'}
          isDisabled={
            !connectedAddress ||
            beneficiary === defaultValues?.beneficiary ||
            !!errors.beneficiary
          }
          isLoading={isUpdatingBeneficiary}
          onClick={() => handleSubmit(onSubmit)}
          type={'submit'}
        >
          Update Beneficiary
        </TransactionButton>
      </div>
    </form>
  )
}

type OracleForm = {
  oracle: string
}

const OracleEdit = ({ swapper }: { swapper: ISwapper }): JSX.Element => {
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)
  const { updateSwapperOracle, isUpdatingOracle } = useUpdateSwapper(
    swapper.address,
  )

  const {
    control,
    watch,
    handleSubmit,
    setError,
    setValue,
    formState: { defaultValues, errors },
  } = useForm<OracleForm>({
    mode: 'onChange',
    defaultValues: {
      oracle: swapper.oracle.address,
    },
  })
  const oracle = watch('oracle')

  const onSubmit = useCallback(
    (data: OracleForm) => {
      updateSwapperOracle(data.oracle)
    },
    [updateSwapperOracle],
  )

  return (
    <form onSubmit={handleSubmit(onSubmit)} className="space-y-2">
      <OracleSelector
        control={control}
        inputName={'oracle'}
        setValue={setValue}
        setError={setError}
      />
      <div className="flex justify-end">
        <TransactionButton
          chainId={swapper.chainId}
          variant={'default'}
          isDisabled={
            !connectedAddress ||
            oracle === defaultValues?.oracle ||
            !!errors.oracle
          }
          isLoading={isUpdatingOracle}
          onClick={() => handleSubmit(onSubmit)}
          type={'submit'}
        >
          Update Oracle
        </TransactionButton>
      </div>
    </form>
  )
}

type DefaultScaledOfferFactorForm = {
  defaultScaledOfferFactor: number
}

const DefaultScaledOfferFactorEdit = ({
  swapper,
}: {
  swapper: ISwapper
}): JSX.Element => {
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)
  const {
    updateSwapperDefaultScaledOfferFactor,
    isUpdatingDefaultScaledOfferFactor,
  } = useUpdateSwapper(swapper.address)
  const formattedScaledOfferFactor =
    (Number(PERCENTAGE_SCALE) - swapper.defaultScaledOfferFactor) / 1e4

  const {
    control,
    watch,
    handleSubmit,
    setValue,
    formState: { defaultValues, errors },
  } = useForm<DefaultScaledOfferFactorForm>({
    mode: 'onChange',
    defaultValues: {
      defaultScaledOfferFactor: formattedScaledOfferFactor,
    },
  })
  const defaultScaledOfferFactor = watch('defaultScaledOfferFactor')

  const onSubmit = useCallback(
    (data: DefaultScaledOfferFactorForm) => {
      updateSwapperDefaultScaledOfferFactor(data.defaultScaledOfferFactor)
    },
    [updateSwapperDefaultScaledOfferFactor],
  )

  return (
    <form onSubmit={handleSubmit(onSubmit)} className="space-y-2">
      <InputRow
        label="Discount incentive"
        tooltip="This allows swaps to happen automatically"
        input={
          <ScaleFactorSelector
            control={control}
            inputName={'defaultScaledOfferFactor'}
            setValue={setValue}
          />
        }
      />
      <div className="flex justify-end">
        <TransactionButton
          chainId={swapper.chainId}
          variant={'default'}
          isDisabled={
            !connectedAddress ||
            defaultScaledOfferFactor ===
              defaultValues?.defaultScaledOfferFactor ||
            !!errors.defaultScaledOfferFactor
          }
          isLoading={isUpdatingDefaultScaledOfferFactor}
          onClick={() => handleSubmit(onSubmit)}
          type={'submit'}
        >
          Update Discount Incentive
        </TransactionButton>
      </div>
    </form>
  )
}

export type PairOverridesForm = {
  pairOverrides: {
    pairId: string
    scaledOfferFactor: number
  }[]
}

const PairOverridesEdit = ({ swapper }: { swapper: ISwapper }): JSX.Element => {
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)
  const { updateSwapperPairOverrides, isUpdatingPairOverrides } =
    useUpdateSwapper(swapper.address)

  const {
    control,
    handleSubmit,
    setValue,
    formState: { errors },
  } = useForm<PairOverridesForm>({
    mode: 'onChange',
    defaultValues: {
      pairOverrides: Object.keys(swapper.scaledOfferFactorOverrides).map(
        (pairId) => {
          const pairOverrideData = swapper.scaledOfferFactorOverrides[pairId]
          const formattedScaledOfferFactor =
            (1e6 - pairOverrideData.scaledOfferFactor) / 1e4

          return {
            pairId,
            scaledOfferFactor: formattedScaledOfferFactor,
          }
        },
      ),
    },
  })
  const {
    fields: pairOverrideFields,
    append: addPairOverride,
    remove: removePairOverride,
  } = useFieldArray({
    name: 'pairOverrides',
    control,
  })

  const onSubmit = useCallback(
    (data: PairOverridesForm) => {
      const originalOverridePairIds = Object.keys(
        swapper.scaledOfferFactorOverrides,
      )
      const currentOverrides = data.pairOverrides.map((pairOverride) => {
        const [base, quote] = pairOverride.pairId.split('-')
        return {
          pairId: pairOverride.pairId,
          base,
          quote,
          scaledOfferFactor: pairOverride.scaledOfferFactor,
        }
      })
      const updatedOverrides = currentOverrides.filter((pairOverride) => {
        const scaledFactorChanged =
          swapper.scaledOfferFactorOverrides[pairOverride.pairId]
            ?.scaledOfferFactor !==
          1e6 - 1e4 * pairOverride.scaledOfferFactor
        return scaledFactorChanged
      })
      const removedOverridePairIds = originalOverridePairIds.filter(
        (pairId) => {
          const updateIncludesPairId =
            currentOverrides.filter(
              (overrideData) => overrideData.pairId === pairId,
            ).length > 0
          return !updateIncludesPairId
        },
      )

      updateSwapperPairOverrides(
        updatedOverrides.concat(
          removedOverridePairIds.map((pairId) => {
            const [base, quote] = pairId.split('-')
            return {
              pairId,
              base,
              quote,
              scaledOfferFactor: 100,
            }
          }),
        ),
      )
    },
    [swapper.scaledOfferFactorOverrides, updateSwapperPairOverrides],
  )

  return (
    <form onSubmit={handleSubmit(onSubmit)} className="space-y-2">
      <CustomOverrides
        control={control}
        pairOverrideFields={pairOverrideFields}
        tokenToBeneficiary={swapper.tokenToBeneficiary}
        setValue={setValue}
        addPairOverride={addPairOverride}
        removePairOverride={removePairOverride}
      />
      <div className="flex justify-end">
        <TransactionButton
          chainId={swapper.chainId}
          variant={'default'}
          isDisabled={!connectedAddress || !!errors.pairOverrides}
          isLoading={isUpdatingPairOverrides}
          onClick={() => handleSubmit(onSubmit)}
          type={'submit'}
        >
          Update Scale Factor Overrides
        </TransactionButton>
      </div>
    </form>
  )
}

export const CustomOverrides = ({
  control,
  pairOverrideFields,
  tokenToBeneficiary,
  setValue,
  addPairOverride,
  removePairOverride,
}: {
  control: Control<PairOverridesForm>
  pairOverrideFields: FieldArrayWithId<
    PairOverridesForm,
    'pairOverrides',
    'id'
  >[]
  tokenToBeneficiary: string
  setValue: UseFormSetValue<PairOverridesForm>
  addPairOverride: UseFieldArrayAppend<PairOverridesForm, 'pairOverrides'>
  removePairOverride: UseFieldArrayRemove
}): JSX.Element => {
  const {
    control: newOverrideTokenControl,
    setValue: newOverrideTokenSetValue,
    setError: newOverrideTokenSetError,
  } = useForm<{
    newOverrideToken: string
  }>({
    mode: 'onChange',
    defaultValues: {
      newOverrideToken: '',
    },
  })
  const newOverrideToken = useWatch({
    control: newOverrideTokenControl,
    name: 'newOverrideToken',
  })

  const [isAddingPairOverride, setIsAddingPairOverride] = useState(false)

  const existingPairOverrides = useMemo(() => {
    return pairOverrideFields
      .map((pairOverrideField) => {
        const pairId = pairOverrideField.pairId
        if (pairId === 'default') return ''
        return pairId.split('-')[0]
      })
      .filter((token) => token !== '')
  }, [pairOverrideFields])

  useEffect(() => {
    if (isAddingPairOverride) {
      if (newOverrideToken && isAddress(newOverrideToken)) {
        // Can't have the same pair twice
        if (existingPairOverrides.includes(newOverrideToken)) return

        const pairId = `${newOverrideToken}-${tokenToBeneficiary}`
        addPairOverride({
          pairId,
          scaledOfferFactor: DEFAULT_SCALED_OFFER_FACTOR,
        })
        newOverrideTokenSetValue('newOverrideToken', '')
        setIsAddingPairOverride(false)
      }
    }
  }, [
    isAddingPairOverride,
    newOverrideToken,
    existingPairOverrides,
    tokenToBeneficiary,
    addPairOverride,
    newOverrideTokenSetValue,
  ])

  return (
    <div className="w-full space-y-3 rounded border border-gray-200 bg-transparent p-3 dark:border-gray-700">
      <div className="hidden space-y-2 md:block">
        {pairOverrideFields.map((pairOverride, index) => {
          return (
            <InputRow
              key={`pair-override-${index}`}
              label={
                <PairName
                  key={`pair-override-${index}`}
                  pairName={pairOverride.pairId}
                />
              }
              input={
                <div className="flex items-center">
                  <OverrideOptions
                    control={control}
                    setValue={setValue}
                    pairOverridesIndex={index}
                  />
                  <div className={'w-8'}>
                    <Button
                      type="button"
                      circle
                      onClick={() => removePairOverride(index)}
                      size="xs"
                      variant="gray"
                    >
                      <XMarkIcon />
                    </Button>
                  </div>
                </div>
              }
            />
          )
        })}
        {isAddingPairOverride ? (
          <div className="flex items-stretch space-x-2 text-xs">
            <div className="w-full md:max-w-xs">
              <TokenInput
                control={newOverrideTokenControl}
                inputName={'newOverrideToken'}
                setValue={newOverrideTokenSetValue}
                setError={newOverrideTokenSetError}
                hiddenTokens={existingPairOverrides}
              />
            </div>
            <Button
              type="button"
              circle
              onClick={() => setIsAddingPairOverride(false)}
              size="xs"
              variant="gray"
            >
              <XMarkIcon />
            </Button>
          </div>
        ) : (
          <button
            type="button"
            disabled={!tokenToBeneficiary}
            onClick={() => setIsAddingPairOverride(true)}
            className={`rounded border border-gray-200 px-3 py-2 text-xs transition ${
              !tokenToBeneficiary
                ? `cursor-not-allowed bg-black/5 dark:bg-white/5`
                : `hover:border-gray-300 dark:hover:border-gray-600`
            } dark:border-gray-700`}
          >
            Add override
          </button>
        )}
      </div>
    </div>
  )
}

const OverrideOptions = ({
  control,
  pairOverridesIndex,
  setValue,
}: {
  control: Control<PairOverridesForm>
  pairOverridesIndex: number
  setValue: UseFormSetValue<PairOverridesForm>
}): JSX.Element => {
  return (
    <div className="w-full">
      <ScaleFactorSelector
        control={control}
        inputName={`pairOverrides.${pairOverridesIndex}.scaledOfferFactor`}
        setValue={setValue}
      />
    </div>
  )
}
