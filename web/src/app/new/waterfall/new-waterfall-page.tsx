'use client'

import React, { useCallback, useEffect, useState } from 'react'

import {
  CheckCircleIcon,
  InformationCircleIcon,
} from '@heroicons/react/20/solid'
import { round, sumBy } from 'lodash'
import { ChevronRight } from 'lucide-react'
import {
  useForm,
  useFieldArray,
  FieldArrayWithId,
  useWatch,
  UseFieldArrayReplace,
  FormProvider,
  useFormContext,
} from 'react-hook-form'

import Group, { GroupHeader, GroupButton } from '~/components/Group'
import SplitsLink from '~/components/Link'
import Message from '~/components/Message'
import NewContractHeader from '~/components/NewContractHeader'
import AddressInput from '~/components/inputs/AddressInput'
import InputRow from '~/components/inputs/InputRow'
import NumberInput from '~/components/inputs/NumberInput'
import TokenInput from '~/components/inputs/custom/TokenInput'
import OneColumnLayout from '~/components/page-layouts/OneColumnLayout'
import { ControllerSelector } from '~/components/split-editor/ControllerSelector'
import DistributorFeeSection from '~/components/split-editor/DistributorFeeSection'
import { EMPTY_RECIPIENT } from '~/components/split-editor/SplitRecipientsSetter'
import { SplitTableFooter } from '~/components/split-editor/SplitTableFooter'
import WaterfallSplitAddressEntry, {
  WaterfallForm,
  WaterfallFormTranche,
} from '~/components/split-editor/WaterfallSplitAddressEntry'
import TransactionButton from '~/components/wallet/TransactionButton'
import { ADDRESS_ZERO } from '~/constants/addresses'
import { CHAIN_INFO } from '~/constants/chains'
import { SPLIT_RECIPIENT_MAX_DECIMALS } from '~/constants/splits'
import { useAppSelector } from '~/hooks/redux'
import { useLookupImmutableSplits } from '~/hooks/useSplitAction'
import { useCreateRecoup } from '~/hooks/useTemplateAction'
import { useTokenMetadata } from '~/hooks/useTokens'
import { useCreateWaterfallModule } from '~/hooks/useWaterfallActions'
import { selectWeb3Chain } from '~/store/splitsSlice'
import { IRecipient } from '~/types'
import { getDefaultDistributionFee } from '~/utils/splits'
import {
  getWaterfallRecipientsAndSizes,
  isValidWaterfallTranche,
} from '~/utils/waterfall'

const EMPTY_TRANCHE = {
  recipients: Array(1).fill(EMPTY_RECIPIENT),
  controller: ADDRESS_ZERO,
  size: undefined,
}

export default function NewWaterfall(): JSX.Element {
  const chain = useAppSelector(selectWeb3Chain)
  const defaultDistributionFee = getDefaultDistributionFee(chain?.id, 2)

  const methods = useForm<WaterfallForm>({
    mode: 'onChange',
    defaultValues: {
      token: '',
      tranches: [
        {
          ...EMPTY_TRANCHE,
          distributionFee: defaultDistributionFee,
        },
        {
          ...EMPTY_TRANCHE,
          distributionFee: defaultDistributionFee,
        },
      ],
    },
  })
  return (
    <OneColumnLayout narrow>
      <div className="space-y-12">
        <NewContractHeader
          type="Waterfall"
          description={
            <div className="max-w-prose text-sm">
              Waterfall lets you set the order in which payouts occur. Each
              tranche will receive their allotted amount before paying out to
              the next tranche. This continues until all tranches are filled.
              The Residual tranche receives all excess funds and non-target
              tokens.{' '}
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
        <FormProvider {...methods}>
          <CreateWaterfallForm />
        </FormProvider>
      </div>
    </OneColumnLayout>
  )
}

const CreateWaterfallForm = (): JSX.Element => {
  const {
    control,
    watch,
    handleSubmit,
    setError,
    setValue,
    trigger,
    formState: { errors },
  } = useFormContext<WaterfallForm>()
  const {
    createRecoup,
    isProcessing: isCreatingRecoup,
    isCreated: isRecoupCreated,
  } = useCreateRecoup()
  const {
    createWaterfallModule,
    isProcessing: isCreatingWaterfall,
    isCreated: isWaterfallCreated,
  } = useCreateWaterfallModule()
  const chain = useAppSelector(selectWeb3Chain)

  const token = watch('token')
  const tranches = watch('tranches')

  const tokenMetadata = useTokenMetadata(token)
  const isValidToken = tokenMetadata?.validToken
  const tokenError = errors?.token
  useEffect(() => {
    if (tokenError && isValidToken) {
      trigger('token')
    }
  }, [isValidToken, token, tokenError, trigger])

  const isValidTranches = tranches.map((tranche, index) => {
    if (!chain?.id) return false

    const isResidual = index === tranches.length - 1
    return isValidWaterfallTranche(chain.id, tranche, isResidual)
  })
  const allTranchesValid = isValidTranches.every((val) => val === true)

  const isValidWaterfallForm = isValidToken && allTranchesValid

  const {
    splitIds: existingSplitIds,
    splitExists,
    isLoading,
  } = useLookupImmutableSplits(
    tranches.map((tranche) => {
      return {
        recipients: tranche.recipients as IRecipient[],
        controller: tranche.controller,
        distributorFee: tranche.distributionFee,
      }
    }),
  )

  const isLoadingExistingSplit = isLoading.some((val) => val === true)

  const submitCreateRecoup = useCallback(
    (data: WaterfallForm) => {
      const nonWaterfallRecipientAddress = undefined
      const nonWaterfallRecipientIndex = data.tranches.length - 1
      createRecoup(
        data.token,
        nonWaterfallRecipientAddress,
        nonWaterfallRecipientIndex,
        data.tranches.map((tranche, index) => {
          const existingSplitId = splitExists[index]
            ? existingSplitIds[index]
            : undefined

          if (existingSplitId) {
            return {
              ...tranche,
              recipients: [
                {
                  address: existingSplitId,
                  ownership: 100,
                },
              ],
            }
          }

          return {
            ...tranche,
            recipients: tranche.recipients.map((recipient) => {
              if (
                recipient.ownership === undefined &&
                tranche.recipients.length > 1
              )
                throw new Error('Ownership required')
              return {
                ...recipient,
                ownership:
                  recipient.ownership === undefined
                    ? 100
                    : round(recipient.ownership, SPLIT_RECIPIENT_MAX_DECIMALS),
              }
            }),
          }
        }),
      )
    },
    [createRecoup, existingSplitIds, splitExists],
  )

  const submitCreateWaterfall = useCallback(
    (data: WaterfallForm) => {
      const { recipients, sizes } = getWaterfallRecipientsAndSizes(
        data.tranches,
        existingSplitIds,
      )
      const nonWaterfallRecipientAddress = recipients[data.tranches.length - 1]
      createWaterfallModule(
        data.token,
        nonWaterfallRecipientAddress,
        recipients,
        sizes,
      )
    },
    [createWaterfallModule, existingSplitIds],
  )

  const onSubmit = useCallback(
    (data: WaterfallForm) => {
      // If we're creating a new split in the form, it's a recoup
      const isCreatingRecoup = data.tranches.some((tranche, index) => {
        if (tranche.recipients.length > 1) {
          const hasExistingSplit =
            !!splitExists[index] && !!existingSplitIds[index]
          if (hasExistingSplit) return false

          // If we've made it here, this tranche has multiple recipients and there is not an
          // existing immutable split. So we need to create a recoup
          return true
        }

        return false
      })

      if (isCreatingRecoup) {
        submitCreateRecoup(data)
      } else {
        submitCreateWaterfall(data)
      }
    },
    [submitCreateRecoup, submitCreateWaterfall, existingSplitIds, splitExists],
  )

  if (chain && !CHAIN_INFO[chain.id].supportsWaterfall)
    return (
      <Message>
        <p className="text-sm">
          Sorry, Waterfall is not supported on this network at this time.
        </p>
      </Message>
    )

  return (
    <form onSubmit={handleSubmit(onSubmit)}>
      <div className="space-y-12 rounded-3xl bg-white p-6 dark:bg-black">
        <Group>
          <InputRow
            label="Target token"
            link="https://github.com/0xSplits/protocol"
            tooltip="All other tokens will be sent to the residual tranche"
            input={
              <TokenInput
                control={control}
                inputName={'token'}
                setValue={setValue}
                setError={setError}
              />
            }
          />
        </Group>

        <WaterfallTranches isValidTranches={isValidTranches} />
        <TransactionButton
          fullWidth
          chainId={chain!.id}
          isDisabled={
            !isValidWaterfallForm ||
            isLoadingExistingSplit ||
            // Created already: a second click would deploy a duplicate.
            isRecoupCreated ||
            isWaterfallCreated
          }
          onClick={() => handleSubmit(onSubmit)}
          type={'submit'}
          isLoading={isCreatingRecoup || isCreatingWaterfall}
        >
          Create Waterfall
        </TransactionButton>
      </div>
    </form>
  )
}

const WaterfallTranches = ({
  isValidTranches,
}: {
  isValidTranches: boolean[]
}): JSX.Element => {
  const { control } = useFormContext<WaterfallForm>()

  const token = useWatch({
    control,
    name: 'token',
  })

  const { fields, append, remove } = useFieldArray({
    name: 'tranches',
    control,
  })
  const tokenMetadata = useTokenMetadata(token)

  const chain = useAppSelector(selectWeb3Chain)
  const defaultDistributionFee = getDefaultDistributionFee(chain?.id, 2)

  useEffect(() => {
    if (fields.length < 2)
      append(
        { ...EMPTY_TRANCHE, distributionFee: defaultDistributionFee },
        { shouldFocus: false },
      )
  }, [append, defaultDistributionFee, fields.length])

  return (
    <>
      <div className={'space-y-8'}>
        {fields.map((field, index) => {
          return (
            <WaterfallTranche
              key={field.id}
              isValidTranches={isValidTranches}
              token={token}
              tokenMetadata={tokenMetadata}
              index={index}
              isResidual={index === fields.length - 1}
              remove={remove}
            />
          )
        })}
        <Group>
          <GroupButton
            onClick={() => {
              append({
                ...EMPTY_TRANCHE,
                distributionFee: defaultDistributionFee,
              })
            }}
          >
            Add tranche
          </GroupButton>
        </Group>
      </div>
    </>
  )
}

const WaterfallTranche = ({
  isValidTranches,
  index,
  token,
  tokenMetadata,
  isResidual,
  remove,
}: {
  index: number
  isValidTranches: boolean[]
  token?: string
  tokenMetadata?: { logoUri: string; symbol: string }
  isResidual?: boolean
  remove: (index?: number | number[]) => void
}) => {
  const { control } = useFormContext<WaterfallForm>()

  const recipients = useWatch({
    control,
    name: `tranches.${index}.recipients`,
  })

  const { replace } = useFieldArray({
    name: `tranches.${index}.recipients`,
    control,
  })

  const isValidTier = isValidTranches[index]
  const isSplit = recipients.length > 1

  return (
    <div>
      <Group>
        <>
          <GroupHeader
            buttonProps={{
              onClick: () => {
                remove(index)
              },
            }}
          >
            <div className="flex space-x-2">
              <div>
                {isResidual ? 'Residual tranche' : `Tranche ${index + 1}`}
              </div>
              <div
                className={`flex items-center text-xs text-green-500 transition ${
                  isValidTier
                    ? `translate-x-0 opacity-100`
                    : `translate-x-2 opacity-0`
                }`}
              >
                <CheckCircleIcon className="mr-1 h-3.5 w-3.5" /> Valid tier
              </div>
            </div>
          </GroupHeader>

          {!isResidual && (
            <InputRow
              label="Allotted amount"
              tooltip="The maximum number of tokens sent to this tranche's recipient(s)"
              input={
                <NumberInput
                  control={control}
                  inputName={`tranches.${index}.size`}
                  placeholder={'0.00'}
                  decimalScale={4}
                  unit={tokenMetadata?.symbol}
                  token={token}
                />
              }
            />
          )}
          <TrancheRecipients trancheIndex={index} />
        </>
      </Group>
      {isSplit && <TrancheSplitFooter trancheIndex={index} replace={replace} />}
    </div>
  )
}

const TrancheRecipients = ({
  trancheIndex,
}: {
  trancheIndex: number
}): JSX.Element => {
  const { control, setValue } = useFormContext<WaterfallForm>()

  const {
    fields: trancheRecipients,
    append: appendTrancheRecipient,
    remove: removeTrancheRecipient,
  } = useFieldArray({
    name: `tranches.${trancheIndex}.recipients`,
    control,
  })

  useEffect(() => {
    if (trancheRecipients.length === 0) {
      appendTrancheRecipient(EMPTY_RECIPIENT)
    } else if (trancheRecipients.length === 1) {
      setValue(`tranches.${trancheIndex}.recipients.${0}.ownership`, undefined)
    }
  }, [trancheRecipients.length, trancheIndex, appendTrancheRecipient, setValue])

  return (
    <>
      {trancheRecipients.length === 1 ? (
        <TrancheSingleAddress
          trancheIndex={trancheIndex}
          remove={removeTrancheRecipient}
        />
      ) : (
        <TrancheMultipleAddress
          trancheIndex={trancheIndex}
          fields={trancheRecipients}
          remove={removeTrancheRecipient}
        />
      )}
      <GroupButton
        onClick={() => {
          appendTrancheRecipient(EMPTY_RECIPIENT)
        }}
      >
        Add recipient
      </GroupButton>
    </>
  )
}

const TrancheSingleAddress = ({
  trancheIndex,
  remove,
}: {
  trancheIndex: number
  remove: (index?: number | number[]) => void
}): JSX.Element => {
  const { control, setError, setValue } = useFormContext<WaterfallForm>()

  return (
    <>
      <AddressInput
        inputName={`tranches.${trancheIndex}.recipients.0.address`}
        key={`waterfall-single-address-${trancheIndex}`}
        placeholder={'Enter address or ENS...'}
        control={control}
        setValue={setValue}
        setError={setError}
        onClearInput={remove}
      />
    </>
  )
}

const TrancheMultipleAddress = ({
  trancheIndex,
  fields,
  remove,
}: {
  trancheIndex: number
  fields: FieldArrayWithId<WaterfallFormTranche>[]
  remove: (index?: number | number[]) => void
}): JSX.Element => {
  const { control, setError, setValue } = useFormContext<WaterfallForm>()

  return (
    <>
      {fields.map((field, index) => (
        <WaterfallSplitAddressEntry
          key={`waterfall-split-${trancheIndex}-${field.id}`}
          trancheIndex={trancheIndex}
          index={index}
          control={control}
          setValue={setValue}
          setError={setError}
          remove={remove}
        />
      ))}
    </>
  )
}

const TrancheSplitFooter = ({
  trancheIndex,
  replace,
}: {
  trancheIndex: number
  replace: UseFieldArrayReplace<WaterfallForm, `tranches.${number}.recipients`>
}): JSX.Element => {
  const { control, setError, setValue } = useFormContext<WaterfallForm>()

  const [isSettingsExpanded, setIsSettingsExpanded] = useState<boolean>(false)

  const recipients = useWatch({
    control,
    name: `tranches.${trancheIndex}.recipients`,
  })
  const totalAllocated = sumBy(recipients, (r) => r.ownership || 0)

  return (
    <div className="mt-2">
      <SplitTableFooter
        totalAllocated={totalAllocated}
        menuOptions={[]}
        decimalScale={SPLIT_RECIPIENT_MAX_DECIMALS}
        recipients={recipients}
        onReplaceRecipients={(newRecipients) => {
          replace(Array(newRecipients.length).fill(EMPTY_RECIPIENT))
          newRecipients.map((recipient, index) => {
            setValue(`tranches.${trancheIndex}.recipients.${index}`, recipient)
          })
        }}
      />

      <button
        type="button"
        className="mt-3 flex items-center px-3 text-xs text-gray-500 focus:outline-none"
        onClick={() => setIsSettingsExpanded(!isSettingsExpanded)}
      >
        <ChevronRight
          className={`mr-1 h-3.5 w-3.5 transition ${
            !isSettingsExpanded ? `rotate-0` : `rotate-90`
          }`}
        />
        Split Settings
      </button>
      {isSettingsExpanded && (
        <div className="space-y-0.5 pl-3">
          <Message
            variant="warning"
            className="rounded-b-none rounded-t-xl"
            icon={<InformationCircleIcon className="w-4" />}
          >
            <p>
              We recommend using these default settings unless you&apos;re
              familiar with how Splits work &amp; know what you&apos;re doing.
            </p>
          </Message>
          <InputRow
            label="Controller"
            tooltip="If set, this account can modify the Split after it's been created"
            input={
              <ControllerSelector
                control={control}
                inputName={`tranches.${trancheIndex}.controller`}
                setValue={setValue}
                setError={setError}
              />
            }
          />
          <InputRow
            label="Distribution bounty"
            className="rounded-b-xl"
            tooltip={`Offer a bounty so third parties distribute balances. If disabled, each balance must be manually distributed.`}
            input={
              <DistributorFeeSection
                inputName={`tranches.${trancheIndex}.distributionFee`}
                numRecipients={recipients.length}
                setValue={setValue}
                control={control}
              />
            }
          />
        </div>
      )}
    </div>
  )
}
