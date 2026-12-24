'use client'

import React, { useCallback, useEffect, useRef } from 'react'

import {
  DIVERSIFIER_CHAIN_IDS,
  ORACLE_CHAIN_IDS,
} from '@0xsplits/splits-sdk/constants'
import { round, sumBy } from 'lodash'
import { useFieldArray, useForm } from 'react-hook-form'
import { isAddress } from 'viem'

import Group, { GroupButton, GroupHeader } from '~/components/Group'
import SplitsLink from '~/components/Link'
import Message from '~/components/Message'
import NewContractHeader from '~/components/NewContractHeader'
import {
  DiversifierOutputTokenSelector,
  OracleSelector,
  PASS_THROUGH_TOKEN_ADDRESS,
  ScaleFactorSelector,
} from '~/components/SwapperDisplay'
import AddressInput from '~/components/inputs/AddressInput'
import InputRow from '~/components/inputs/InputRow'
import NumberInput from '~/components/inputs/NumberInput'
import OneColumnLayout from '~/components/page-layouts/OneColumnLayout'
import { ControllerSelector } from '~/components/split-editor/ControllerSelector'
import {
  AdvancedSettings,
  DiscountSettings,
  PairOverridesForm,
  SAME_TOKEN_SCALED_OFFER_FACTOR,
  pairIdOf,
  pairOverridesOf,
} from '~/components/split-editor/SwapSettings'
import TransactionButton from '~/components/wallet/TransactionButton'
import { getSplitsUniV3OracleAddress } from '~/constants/addresses'
import {
  MAX_SPLIT_OWNERSHIP,
  MIN_SPLIT_OWNERSHIP,
  SPLIT_RECIPIENT_MAX_DECIMALS,
} from '~/constants/splits'
import { useAppSelector } from '~/hooks/redux'
import { useCreateDiversifier } from '~/hooks/useTemplateAction'
import {
  selectWeb3Chain,
  selectWeb3ConnectedAddress,
} from '~/store/splitsSlice'
import { DEFAULT_SCALED_OFFER_FACTOR } from '~/utils/swapper'

type DestinationsForm = {
  recipients: {
    ownership: number | undefined
    // A token, or that the share is passed on as it comes.
    outputToken: string
    beneficiary: string
  }[]
}

type SettingsForm = {
  owner: string
  oracle: string
  defaultScaledOfferFactor: number
}

const EMPTY_DESTINATION = {
  ownership: undefined,
  outputToken: '',
  beneficiary: '',
}

export default function NewDiversifier(): JSX.Element {
  return (
    <OneColumnLayout narrow>
      <div className="space-y-12">
        <NewContractHeader
          type="Diversifier"
          description={
            <div className="max-w-prose text-sm">
              Diversifier automatically splits and swaps an income stream into
              multiple tokens. You can use this contract to diversify an income
              stream before it hits your wallet.{' '}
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
        <CreateDiversifierForm />
      </div>
    </OneColumnLayout>
  )
}

const CreateDiversifierForm = (): JSX.Element => {
  const chain = useAppSelector(selectWeb3Chain)
  const { createDiversifier, isProcessing, isCreated } = useCreateDiversifier()

  const {
    control,
    watch,
    handleSubmit,
    setValue,
    setError,
    formState: { errors },
  } = useForm<DestinationsForm>({
    mode: 'onChange',
    defaultValues: { recipients: [EMPTY_DESTINATION, EMPTY_DESTINATION] },
  })
  const {
    fields: recipientFields,
    append: addRecipient,
    remove: removeRecipient,
  } = useFieldArray({ control, name: 'recipients' })
  useEffect(() => {
    if (recipientFields.length < 2)
      addRecipient(EMPTY_DESTINATION, { shouldFocus: false })
  }, [addRecipient, recipientFields.length])

  const {
    control: settingsControl,
    watch: watchSettings,
    setValue: setSettingsValue,
    setError: setSettingsError,
    getValues: getSettings,
    formState: { errors: settingsErrors },
  } = useForm<SettingsForm>({
    mode: 'onChange',
    defaultValues: {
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
  } = useFieldArray({ name: 'pairOverrides', control: overridesControl })

  // The owner and the beneficiaries of the first two destinations are the
  // connected wallet unless another choice is made. Without a wallet they
  // have to be entered.
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)
  const hasWalletDefaults = useRef(false)
  useEffect(() => {
    if (!connectedAddress || hasWalletDefaults.current) return
    hasWalletDefaults.current = true
    setSettingsValue('owner', connectedAddress)
    setValue('recipients.0.beneficiary', connectedAddress)
    setValue('recipients.1.beneficiary', connectedAddress)
  }, [connectedAddress, setSettingsValue, setValue])

  // The oracle is the one of the network unless another is entered.
  const chainId = chain?.id
  useEffect(() => {
    if (chainId)
      setSettingsValue('oracle', getSplitsUniV3OracleAddress(chainId))
  }, [chainId, setSettingsValue])

  const recipients = watch('recipients')
  const owner = watchSettings('owner')
  const oracle = watchSettings('oracle')
  const defaultScaledOfferFactor = watchSettings('defaultScaledOfferFactor')

  // A token that shares are swapped into for the first time gets the
  // discount of a token traded into itself.
  const outputTokens = [
    ...new Set(
      recipients
        .map((recipient) => recipient.outputToken)
        .filter((token) => isAddress(token)),
    ),
  ]
  const outputTokenKey = outputTokens.join(',')
  const hadOutputToken = useRef(new Set<string>())
  useEffect(() => {
    outputTokenKey
      .split(',')
      .filter(Boolean)
      .forEach((token) => {
        if (hadOutputToken.current.has(token)) return
        hadOutputToken.current.add(token)
        addPairOverride({
          pairId: pairIdOf(token, token),
          scaledOfferFactor: SAME_TOKEN_SCALED_OFFER_FACTOR,
        })
      })
  }, [outputTokenKey, addPairOverride])

  const totalAllocated = sumBy(recipients, (r) => r.ownership || 0)
  const isValidRecipients =
    recipients.length >= 2 &&
    recipients.every(
      (recipient) =>
        isAddress(recipient.beneficiary) &&
        !!recipient.ownership &&
        recipient.ownership < 100 &&
        (recipient.outputToken === PASS_THROUGH_TOKEN_ADDRESS ||
          isAddress(recipient.outputToken)),
    ) &&
    round(totalAllocated, SPLIT_RECIPIENT_MAX_DECIMALS) === 100
  // A share that is not swapped goes to the account itself, and the Split
  // behind the Diversifier takes an account once.
  const forwarded = recipients
    .filter(
      (recipient) =>
        recipient.outputToken === PASS_THROUGH_TOKEN_ADDRESS &&
        isAddress(recipient.beneficiary),
    )
    .map((recipient) => recipient.beneficiary.toLowerCase())
  const hasRepeatedAccount = new Set(forwarded).size < forwarded.length

  const isValidDiversifier =
    isValidRecipients &&
    !hasRepeatedAccount &&
    !errors.recipients &&
    isAddress(owner) &&
    isAddress(oracle) &&
    typeof defaultScaledOfferFactor === 'number' &&
    defaultScaledOfferFactor < 100 &&
    !settingsErrors.owner &&
    !settingsErrors.oracle &&
    !settingsErrors.defaultScaledOfferFactor &&
    !overridesErrors.pairOverrides

  const onSubmit = useCallback(
    (data: DestinationsForm) => {
      const settings = getSettings()
      createDiversifier({
        owner: settings.owner,
        paused: false,
        oracle: settings.oracle,
        defaultScaledOfferFactor: settings.defaultScaledOfferFactor,
        pairOverrides: pairOverridesOf(getOverrides('pairOverrides')),
        recipients: data.recipients.map((recipient) => {
          if (!recipient.ownership) throw new Error('Ownership required')
          return {
            beneficiary: recipient.beneficiary,
            ownership: round(recipient.ownership, SPLIT_RECIPIENT_MAX_DECIMALS),
            ...(recipient.outputToken !== PASS_THROUGH_TOKEN_ADDRESS && {
              outputToken: recipient.outputToken,
            }),
          }
        }),
      })
    },
    [createDiversifier, getSettings, getOverrides],
  )

  if (
    chain &&
    !(
      DIVERSIFIER_CHAIN_IDS.includes(chain.id) &&
      ORACLE_CHAIN_IDS.includes(chain.id)
    )
  )
    return (
      <Message>
        <p className="text-sm">
          Sorry, Diversifier is not supported on this network at this time.
        </p>
      </Message>
    )

  return (
    <form onSubmit={handleSubmit(onSubmit)}>
      <div className="space-y-12 rounded-3xl bg-white p-6 dark:bg-black">
        <div className="space-y-8">
          {recipientFields.map((recipient, index) => (
            <Group key={recipient.id}>
              <GroupHeader
                isRemovable={index !== 0}
                buttonProps={{ onClick: () => removeRecipient(index) }}
              >
                <>Destination {index + 1}</>
              </GroupHeader>
              <InputRow
                label={'Share of income'}
                tooltip="The amount of total earnings that will be swapped into the output token"
                input={
                  <NumberInput
                    control={control}
                    inputName={`recipients.${index}.ownership`}
                    placeholder={'0.00%'}
                    decimalScale={SPLIT_RECIPIENT_MAX_DECIMALS}
                    minVal={MIN_SPLIT_OWNERSHIP}
                    maxVal={MAX_SPLIT_OWNERSHIP}
                    suffix={'%'}
                  />
                }
              />
              <InputRow
                label={'Output token'}
                tooltip="This is what will be sent to the destination address"
                input={
                  <DiversifierOutputTokenSelector
                    control={control}
                    inputName={`recipients.${index}.outputToken`}
                    setValue={setValue}
                    setError={setError}
                  />
                }
              />
              <InputRow
                label={'Beneficiary'}
                tooltip="This account will receive the output token"
                input={
                  <AddressInput
                    control={control}
                    inputName={`recipients.${index}.beneficiary`}
                    placeholder={'Enter address or ENS...'}
                    setValue={setValue}
                    setError={setError}
                  />
                }
              />
            </Group>
          ))}
          <Group>
            <GroupButton onClick={() => addRecipient(EMPTY_DESTINATION)}>
              Add Destination
            </GroupButton>
          </Group>
        </div>

        <div>
          <Group>
            <InputRow
              label="Owner"
              tooltip="This account has full control & can withdraw any unswappable tokens"
              link="https://github.com/0xSplits/protocol"
              input={
                <ControllerSelector
                  control={settingsControl}
                  inputName={'owner'}
                  setValue={setSettingsValue}
                  setError={setSettingsError}
                  emptyText="Select owner"
                />
              }
            />
            <OracleSelector
              control={settingsControl}
              inputName={'oracle'}
              setValue={setSettingsValue}
              setError={setSettingsError}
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
                      control={settingsControl}
                      inputName={'defaultScaledOfferFactor'}
                      setValue={setSettingsValue}
                    />
                  }
                />
              }
              control={overridesControl}
              setValue={setOverridesValue}
              fields={pairOverrideFields}
              append={addPairOverride}
              remove={removePairOverride}
              outputTokens={outputTokens}
              isPairChosen
            />
          </AdvancedSettings>
        </div>
        <TransactionButton
          fullWidth
          chainId={chain!.id}
          isDisabled={
            !isValidDiversifier ||
            // Created already: a second click would deploy a duplicate.
            isCreated
          }
          onClick={() => handleSubmit(onSubmit)}
          type={'submit'}
          isLoading={isProcessing}
        >
          Create Diversifier
        </TransactionButton>
      </div>
    </form>
  )
}
