'use client'

import React, { useCallback, useEffect, useRef, useState } from 'react'

import {
  DIVERSIFIER_CHAIN_IDS,
  ORACLE_CHAIN_IDS,
} from '@0xsplits/splits-sdk/constants'
import { InformationCircleIcon } from '@heroicons/react/20/solid'
import { round, sumBy } from 'lodash'
import { ChevronRight } from 'lucide-react'
import { useFieldArray, useForm } from 'react-hook-form'
import { isAddress } from 'viem'

import Group, { GroupButton, GroupHeader } from '~/components/Group'
import SplitsLink from '~/components/Link'
import Message from '~/components/Message'
import NewContractHeader from '~/components/NewContractHeader'
import SplitsToggle from '~/components/SplitsToggle'
import {
  OracleNote,
  OracleSelector,
  PASS_THROUGH_TOKEN_ADDRESS,
  ScaleFactorSelector,
} from '~/components/SwapperDisplay'
import {
  EDIT_DIVERSIFIER_EMPTY_RECIPIENT,
  EditDiversifierFormType,
  RecipientOptions,
} from '~/components/account-edit/DiversifierEdit'
import InputRow from '~/components/inputs/InputRow'
import OneColumnLayout from '~/components/page-layouts/OneColumnLayout'
import { ControllerSelector } from '~/components/split-editor/ControllerSelector'
import TransactionButton from '~/components/wallet/TransactionButton'
import {
  ADDRESS_ZERO,
  getSplitsUniV3OracleAddress,
} from '~/constants/addresses'
import { SPLIT_RECIPIENT_MAX_DECIMALS } from '~/constants/splits'
import { useAppSelector } from '~/hooks/redux'
import { useCreateDiversifier } from '~/hooks/useTemplateAction'
import {
  selectWeb3Chain,
  selectWeb3ConnectedAddress,
} from '~/store/splitsSlice'
import { DEFAULT_SCALED_OFFER_FACTOR } from '~/utils/swapper'

type DiversifierSettingsForm = {
  owner: string
  oracle: string
  defaultScaledOfferFactor: number
  paused: boolean
}

export default function NewDiversifier(): JSX.Element {
  return (
    <OneColumnLayout narrow>
      <div className="space-y-12">
        <NewContractHeader
          type="Diversifier"
          description={
            <div className="max-w-prose text-sm">
              Diversifier divides everything it receives among its destinations.
              Each destination gets its share either as it comes or swapped into
              a token of its own. It is made of a wallet that passes income on
              to a Split, and a Swapper for every share that is swapped.{' '}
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

  // The destinations are the list of the page that edits a Diversifier.
  const {
    control,
    watch,
    handleSubmit,
    setValue,
    setError,
    formState: { errors },
  } = useForm<EditDiversifierFormType>({
    mode: 'onChange',
    defaultValues: {
      recipients: [
        EDIT_DIVERSIFIER_EMPTY_RECIPIENT,
        EDIT_DIVERSIFIER_EMPTY_RECIPIENT,
      ],
    },
  })
  const {
    fields: recipientFields,
    append: addRecipient,
    remove: removeRecipient,
  } = useFieldArray({ control, name: 'recipients' })
  useEffect(() => {
    if (recipientFields.length < 2)
      addRecipient(EDIT_DIVERSIFIER_EMPTY_RECIPIENT, { shouldFocus: false })
  }, [addRecipient, recipientFields.length])

  const {
    control: settingsControl,
    watch: watchSettings,
    setValue: setSettingsValue,
    setError: setSettingsError,
    getValues: getSettings,
    formState: { errors: settingsErrors },
  } = useForm<DiversifierSettingsForm>({
    mode: 'onChange',
    defaultValues: {
      owner: '',
      oracle: getSplitsUniV3OracleAddress(chain?.id ?? 1),
      defaultScaledOfferFactor: DEFAULT_SCALED_OFFER_FACTOR,
      paused: false,
    },
  })

  const [isAdvancedExpanded, setIsAdvancedExpanded] = useState(false)

  // The owner is the connected wallet unless another choice is made.
  // Without a wallet it has to be chosen.
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)
  const hasOwnerDefault = useRef(false)
  useEffect(() => {
    if (!connectedAddress || hasOwnerDefault.current) return
    hasOwnerDefault.current = true
    setSettingsValue('owner', connectedAddress)
  }, [connectedAddress, setSettingsValue])

  // The oracle the swaps use unless another is entered is the one of the
  // network.
  const chainId = chain?.id
  useEffect(() => {
    if (chainId)
      setSettingsValue('oracle', getSplitsUniV3OracleAddress(chainId))
  }, [chainId, setSettingsValue])

  const recipients = watch('recipients')
  const owner = watchSettings('owner')
  const oracle = watchSettings('oracle')
  const defaultScaledOfferFactor = watchSettings('defaultScaledOfferFactor')
  const paused = watchSettings('paused')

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
    !settingsErrors.defaultScaledOfferFactor

  const onSubmit = useCallback(
    (data: EditDiversifierFormType) => {
      const settings = getSettings()
      createDiversifier({
        owner: settings.owner,
        paused: settings.paused,
        oracle: settings.oracle,
        defaultScaledOfferFactor: settings.defaultScaledOfferFactor,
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
    [createDiversifier, getSettings],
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
                isRemovable={recipientFields.length > 2}
                buttonProps={{ onClick: () => removeRecipient(index) }}
              >
                <>Destination {index + 1}</>
              </GroupHeader>
              <RecipientOptions
                control={control}
                recipientIndex={index}
                setValue={setValue}
                setError={setError}
                isSwapper
              />
            </Group>
          ))}
          <Group>
            <GroupButton
              variant="secondary"
              type="button"
              onClick={() => addRecipient(EDIT_DIVERSIFIER_EMPTY_RECIPIENT)}
            >
              Add Destination
            </GroupButton>
          </Group>
          <div className="px-3 text-xs text-gray-500">
            {round(totalAllocated, SPLIT_RECIPIENT_MAX_DECIMALS)}% of 100%
            allocated
            {hasRepeatedAccount &&
              '. An account can receive only one share that is not swapped.'}
          </div>
        </div>

        <div className="space-y-2">
          <Group>
            <InputRow
              label="Owner"
              tooltip="If set, this account can change the destinations and their tokens, pause the Diversifier and move the funds it holds. Without an owner the Diversifier can never be changed."
              input={
                <ControllerSelector
                  control={settingsControl}
                  inputName={'owner'}
                  setValue={setSettingsValue}
                  setError={setSettingsError}
                  emptyText="Choose an owner"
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
                  familiar with how Diversifiers work &amp; know what
                  you&apos;re doing.
                </p>
              </Message>
              <OracleSelector
                control={settingsControl}
                inputName={'oracle'}
                setValue={setSettingsValue}
                setError={setSettingsError}
              />
              <InputRow
                label="Discount incentive"
                tooltip="For every share that is swapped: whoever makes the trade gets the tokens this much below the price of the oracle. This allows swaps to happen automatically"
                input={
                  <ScaleFactorSelector
                    control={settingsControl}
                    inputName={'defaultScaledOfferFactor'}
                    setValue={setSettingsValue}
                  />
                }
              />
              <InputRow
                className="rounded-b-xl"
                label="Start paused"
                tooltip="While paused, the Diversifier keeps what it receives. Only the owner can unpause it."
                input={
                  <div className="flex items-center p-3">
                    <SplitsToggle
                      isEnabled={paused}
                      setValue={(enabled) =>
                        setSettingsValue('paused', enabled)
                      }
                    />
                  </div>
                }
              />
              {paused && owner === ADDRESS_ZERO && (
                <Message variant="warning">
                  <p>
                    A paused Diversifier without an owner can never be unpaused.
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
            !isValidDiversifier ||
            (paused && owner === ADDRESS_ZERO) ||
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
