'use client'

import React, { useCallback, useEffect, useRef } from 'react'

import { SWAPPER_CHAIN_IDS } from '@0xsplits/splits-sdk/constants'
import { useFieldArray, useForm } from 'react-hook-form'
import { isAddress } from 'viem'

import Group from '~/components/Group'
import SplitsLink from '~/components/Link'
import Message from '~/components/Message'
import NewContractHeader from '~/components/NewContractHeader'
import {
  OracleSelector,
  ScaleFactorSelector,
} from '~/components/SwapperDisplay'
import AddressInput from '~/components/inputs/AddressInput'
import InputRow from '~/components/inputs/InputRow'
import TokenInput from '~/components/inputs/custom/TokenInput'
import OneColumnLayout from '~/components/page-layouts/OneColumnLayout'
import { ControllerSelector } from '~/components/split-editor/ControllerSelector'
import {
  AdvancedSettings,
  DiscountSettings,
  PairOverridesForm,
  SAME_TOKEN_SCALED_OFFER_FACTOR,
  SwappedTokensNote,
  pairIdOf,
  pairOverridesOf,
} from '~/components/split-editor/SwapSettings'
import TransactionButton from '~/components/wallet/TransactionButton'
import { getSplitsUniV3OracleAddress } from '~/constants/addresses'
import { useAppSelector } from '~/hooks/redux'
import { useCreateSwapper } from '~/hooks/useSwapperActions'
import { useTokenMetadata } from '~/hooks/useTokens'
import {
  selectWeb3Chain,
  selectWeb3ConnectedAddress,
} from '~/store/splitsSlice'
import { DEFAULT_SCALED_OFFER_FACTOR } from '~/utils/swapper'

type SwapperForm = {
  tokenToBeneficiary: string
  beneficiary: string
  owner: string
  oracle: string
  defaultScaledOfferFactor: number
}

export default function NewSwapper(): JSX.Element {
  return (
    <OneColumnLayout narrow>
      <div className="space-y-12">
        <NewContractHeader
          type="Swapper"
          description={
            <div className="max-w-prose text-sm">
              Swapper is a payable smart contract that swaps all tokens received
              into the output token before forwarding to the beneficiary.{' '}
              <SplitsLink
                path={'https://github.com/0xSplits/protocol'}
                underline
                newTab
              >
                Learn more
              </SplitsLink>
            </div>
          }
        />
        <CreateSwapperForm />
      </div>
    </OneColumnLayout>
  )
}

const CreateSwapperForm = (): JSX.Element => {
  const chain = useAppSelector(selectWeb3Chain)
  const { createSwapper, isProcessing, isCreated } = useCreateSwapper()

  const {
    control,
    watch,
    handleSubmit,
    setError,
    setValue,
    trigger,
    formState: { errors },
  } = useForm<SwapperForm>({
    mode: 'onChange',
    defaultValues: {
      tokenToBeneficiary: '',
      beneficiary: '',
      owner: '',
      oracle: getSplitsUniV3OracleAddress(chain?.id ?? 1),
      defaultScaledOfferFactor: DEFAULT_SCALED_OFFER_FACTOR,
    },
  })
  // The discounts for single pairs are a list of their own.
  const {
    control: overridesControl,
    setValue: setOverridesValue,
    getValues: getOverrides,
    formState: { errors: overridesErrors },
  } = useForm<PairOverridesForm>({
    mode: 'onChange',
    defaultValues: { pairOverrides: [] },
  })
  const {
    fields: pairOverrideFields,
    append: addPairOverride,
    remove: removePairOverride,
    replace: replacePairOverrides,
  } = useFieldArray({ name: 'pairOverrides', control: overridesControl })

  // The beneficiary and the owner are the connected wallet unless another
  // choice is made. Without a wallet both have to be entered.
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)
  const hasWalletDefaults = useRef(false)
  useEffect(() => {
    if (!connectedAddress || hasWalletDefaults.current) return
    hasWalletDefaults.current = true
    setValue('beneficiary', connectedAddress)
    setValue('owner', connectedAddress)
  }, [connectedAddress, setValue])

  const tokenToBeneficiary = watch('tokenToBeneficiary')
  const beneficiary = watch('beneficiary')
  const owner = watch('owner')
  const oracle = watch('oracle')
  const defaultScaledOfferFactor = watch('defaultScaledOfferFactor')

  const tokenMetadata = useTokenMetadata(tokenToBeneficiary)
  const isValidToken =
    isAddress(tokenToBeneficiary) && !!tokenMetadata?.validToken
  const tokenError = errors?.tokenToBeneficiary
  useEffect(() => {
    if (tokenError && isValidToken) trigger('tokenToBeneficiary')
  }, [isValidToken, tokenToBeneficiary, tokenError, trigger])

  // The oracle is the one of the network unless another is entered.
  const chainId = chain?.id
  useEffect(() => {
    if (chainId) setValue('oracle', getSplitsUniV3OracleAddress(chainId))
  }, [chainId, setValue])

  // The discounts are for tokens traded into the output token. With a
  // new output token they start over, with the discount of the token
  // traded into itself.
  useEffect(() => {
    replacePairOverrides(
      isAddress(tokenToBeneficiary)
        ? [
            {
              pairId: pairIdOf(tokenToBeneficiary, tokenToBeneficiary),
              scaledOfferFactor: SAME_TOKEN_SCALED_OFFER_FACTOR,
            },
          ]
        : [],
    )
  }, [tokenToBeneficiary, replacePairOverrides])

  const isValidSwapper =
    isValidToken &&
    isAddress(beneficiary) &&
    isAddress(owner) &&
    isAddress(oracle) &&
    typeof defaultScaledOfferFactor === 'number' &&
    defaultScaledOfferFactor < 100 &&
    !errors.beneficiary &&
    !errors.owner &&
    !errors.oracle &&
    !errors.defaultScaledOfferFactor &&
    !overridesErrors.pairOverrides

  const onSubmit = useCallback(
    (data: SwapperForm) => {
      createSwapper({
        owner: data.owner,
        paused: false,
        beneficiary: data.beneficiary,
        tokenToBeneficiary: data.tokenToBeneficiary,
        oracle: data.oracle,
        defaultScaledOfferFactor: data.defaultScaledOfferFactor,
        pairOverrides: pairOverridesOf(getOverrides('pairOverrides')),
      })
    },
    [createSwapper, getOverrides],
  )

  if (chain && !SWAPPER_CHAIN_IDS.includes(chain.id))
    return (
      <Message>
        <p className="text-sm">
          Sorry, Swapper is not supported on this network at this time.
        </p>
      </Message>
    )

  return (
    <form onSubmit={handleSubmit(onSubmit)}>
      <div className="space-y-12 rounded-3xl bg-white p-6 dark:bg-black">
        <div>
          <Group>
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
            <InputRow
              label="Beneficiary"
              tooltip="Swapped tokens will be sent to this address"
              input={
                <AddressInput
                  control={control}
                  inputName={'beneficiary'}
                  setValue={setValue}
                  setError={setError}
                  placeholder={'Enter address or ENS...'}
                />
              }
            />
            <InputRow
              label="Owner"
              tooltip="This account has full control & can withdraw any unswappable tokens"
              link="https://github.com/0xSplits/protocol"
              input={
                <ControllerSelector
                  control={control}
                  inputName={'owner'}
                  setValue={setValue}
                  setError={setError}
                  emptyText="Select owner"
                />
              }
            />
            <OracleSelector
              control={control}
              inputName={'oracle'}
              setValue={setValue}
              setError={setError}
            />
          </Group>
          <AdvancedSettings>
            <DiscountSettings
              defaultInput={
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
              }
              control={overridesControl}
              setValue={setOverridesValue}
              fields={pairOverrideFields}
              append={addPairOverride}
              remove={removePairOverride}
              outputTokens={isValidToken ? [tokenToBeneficiary] : []}
            />
          </AdvancedSettings>
        </div>
        {chain && isValidToken && (
          <SwappedTokensNote
            chainId={chain.id}
            oracleAddress={oracle}
            outputToken={tokenToBeneficiary}
          />
        )}
        <TransactionButton
          fullWidth
          chainId={chain!.id}
          isDisabled={
            !isValidSwapper ||
            // Created already: a second click would deploy a duplicate.
            isCreated
          }
          onClick={() => handleSubmit(onSubmit)}
          type={'submit'}
          isLoading={isProcessing}
        >
          Create Swapper
        </TransactionButton>
      </div>
    </form>
  )
}
