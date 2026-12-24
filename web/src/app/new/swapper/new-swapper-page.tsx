'use client'

import React, { useCallback, useEffect, useRef, useState } from 'react'

import { SWAPPER_CHAIN_IDS } from '@0xsplits/splits-sdk/constants'
import { InformationCircleIcon } from '@heroicons/react/20/solid'
import { ChevronRight } from 'lucide-react'
import { useFieldArray, useForm } from 'react-hook-form'
import { isAddress } from 'viem'

import Group from '~/components/Group'
import SplitsLink from '~/components/Link'
import Message from '~/components/Message'
import NewContractHeader from '~/components/NewContractHeader'
import SplitsToggle from '~/components/SplitsToggle'
import {
  OracleNote,
  OracleSelector,
  ScaleFactorSelector,
} from '~/components/SwapperDisplay'
import {
  CustomOverrides,
  PairOverridesForm,
} from '~/components/account-edit/SwapperEdit'
import AddressInput from '~/components/inputs/AddressInput'
import InputRow from '~/components/inputs/InputRow'
import TokenInput from '~/components/inputs/custom/TokenInput'
import OneColumnLayout from '~/components/page-layouts/OneColumnLayout'
import { ControllerSelector } from '~/components/split-editor/ControllerSelector'
import TransactionButton from '~/components/wallet/TransactionButton'
import {
  ADDRESS_ZERO,
  getSplitsUniV3OracleAddress,
} from '~/constants/addresses'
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
  paused: boolean
}

export default function NewSwapper(): JSX.Element {
  return (
    <OneColumnLayout narrow>
      <div className="space-y-12">
        <NewContractHeader
          type="Swapper"
          description={
            <div className="max-w-prose text-sm">
              Swapper turns everything it receives into one output token and
              sends that to the beneficiary. Anyone can make the trade: they
              take the tokens the Swapper holds and pay the output token for
              them, at the price of the oracle less a discount that is their
              incentive.{' '}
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
      paused: false,
    },
  })
  // The discounts for single pairs are a list of their own, as on the
  // page that edits a Swapper.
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

  const [isAdvancedExpanded, setIsAdvancedExpanded] = useState(false)

  // The owner is the connected wallet unless another choice is made.
  // Without a wallet it has to be chosen.
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)
  const hasOwnerDefault = useRef(false)
  useEffect(() => {
    if (!connectedAddress || hasOwnerDefault.current) return
    hasOwnerDefault.current = true
    setValue('owner', connectedAddress)
  }, [connectedAddress, setValue])

  const tokenToBeneficiary = watch('tokenToBeneficiary')
  const beneficiary = watch('beneficiary')
  const owner = watch('owner')
  const oracle = watch('oracle')
  const defaultScaledOfferFactor = watch('defaultScaledOfferFactor')
  const paused = watch('paused')

  const tokenMetadata = useTokenMetadata(tokenToBeneficiary)
  const isValidToken =
    isAddress(tokenToBeneficiary) && !!tokenMetadata?.validToken
  const tokenError = errors?.tokenToBeneficiary
  useEffect(() => {
    if (tokenError && isValidToken) trigger('tokenToBeneficiary')
  }, [isValidToken, tokenToBeneficiary, tokenError, trigger])

  // The oracle the Swapper uses unless another is entered is the one of
  // the network.
  const chainId = chain?.id
  useEffect(() => {
    if (chainId) setValue('oracle', getSplitsUniV3OracleAddress(chainId))
  }, [chainId, setValue])

  // A discount for a pair is for a token traded into the output token.
  useEffect(() => {
    replacePairOverrides([])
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
        paused: data.paused,
        beneficiary: data.beneficiary,
        tokenToBeneficiary: data.tokenToBeneficiary,
        oracle: data.oracle,
        defaultScaledOfferFactor: data.defaultScaledOfferFactor,
        pairOverrides: getOverrides('pairOverrides').map((pairOverride) => {
          const [base, quote] = pairOverride.pairId.split('-')
          return {
            base,
            quote,
            scaledOfferFactor: pairOverride.scaledOfferFactor,
          }
        }),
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
        <div className="space-y-2">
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
              tooltip="If set, this account can change the Swapper, pause it and move the funds it holds. Without an owner the Swapper can never be changed."
              input={
                <ControllerSelector
                  control={control}
                  inputName={'owner'}
                  setValue={setValue}
                  setError={setError}
                  emptyText="Choose an owner"
                />
              }
            />
            <InputRow
              label="Discount incentive"
              tooltip="Whoever makes the trade gets the tokens this much below the price of the oracle. This allows swaps to happen automatically"
              input={
                <ScaleFactorSelector
                  control={control}
                  inputName={'defaultScaledOfferFactor'}
                  setValue={setValue}
                />
              }
            />
          </Group>

          <div className="px-3 text-xs text-gray-500">
            Without an owner, a token the oracle has no price for can never be
            recovered.
          </div>
          <OracleNote oracle={oracle} />

          <button
            type="button"
            className="mt-3 flex items-center px-3 text-xs text-gray-500 focus:outline-none"
            onClick={() => setIsAdvancedExpanded(!isAdvancedExpanded)}
          >
            <ChevronRight
              className={`mr-1 h-3.5 w-3.5 transition ${
                !isAdvancedExpanded ? `rotate-0` : `rotate-90`
              }`}
            />
            Advanced settings
          </button>
          {isAdvancedExpanded && (
            <div className="space-y-0.5">
              <Message
                variant="warning"
                className="rounded-b-none rounded-t-xl"
                icon={<InformationCircleIcon className="w-4" />}
              >
                <p>
                  We recommend using these default settings unless you&apos;re
                  familiar with how Swappers work &amp; know what you&apos;re
                  doing.
                </p>
              </Message>
              <OracleSelector
                control={control}
                inputName={'oracle'}
                setValue={setValue}
                setError={setError}
              />
              <div className="hidden md:block">
                <InputRow
                  label="Discount per token"
                  tooltip="A discount of its own for a token the Swapper receives, in place of the discount incentive above"
                  input={
                    <div className="p-2">
                      <CustomOverrides
                        control={overridesControl}
                        pairOverrideFields={pairOverrideFields}
                        tokenToBeneficiary={
                          isValidToken ? tokenToBeneficiary : ''
                        }
                        setValue={setOverridesValue}
                        addPairOverride={addPairOverride}
                        removePairOverride={removePairOverride}
                      />
                    </div>
                  }
                />
              </div>
              <InputRow
                className="rounded-b-xl"
                label="Start paused"
                tooltip="While paused, the Swapper keeps what it receives and nobody can trade with it. Only the owner can unpause it."
                input={
                  <div className="flex items-center p-3">
                    <SplitsToggle
                      isEnabled={paused}
                      setValue={(enabled) => setValue('paused', enabled)}
                    />
                  </div>
                }
              />
              {paused && owner === ADDRESS_ZERO && (
                <Message variant="warning">
                  <p>
                    A paused Swapper without an owner can never be unpaused.
                  </p>
                </Message>
              )}
            </div>
          )}
        </div>
        <TransactionButton
          fullWidth
          chainId={chain!.id}
          isDisabled={
            !isValidSwapper ||
            (paused && owner === ADDRESS_ZERO) ||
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
