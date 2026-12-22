'use client'

import React, { useCallback, useEffect } from 'react'

import { SPLITS_V2_SUPPORTED_CHAIN_IDS } from '@0xsplits/splits-sdk'
import { round, sumBy, isEmpty, sortBy } from 'lodash'
import { useSearchParams } from 'next/navigation'
import {
  useForm,
  useFieldArray,
  Control,
  UseFormSetValue,
} from 'react-hook-form'
import { getAddress, isAddress } from 'viem'

import Group from '~/components/Group'
import { SponsorLabel } from '~/components/Label'
import Link from '~/components/Link'
import Message from '~/components/Message'
import NewContractHeader from '~/components/NewContractHeader'
import InputRow from '~/components/inputs/InputRow'
import NumberSelectInput from '~/components/inputs/NumberSelectInput'
import OneColumnLayout from '~/components/page-layouts/OneColumnLayout'
import { ControllerSelector } from '~/components/split-editor/ControllerSelector'
import DistributorFeeSection from '~/components/split-editor/DistributorFeeSection'
import SplitRecipientsSetter, {
  EMPTY_RECIPIENT,
} from '~/components/split-editor/SplitRecipientsSetter'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '~/components/ui/collapsible'
import TransactionButton from '~/components/wallet/TransactionButton'
import { ADDRESS_ZERO } from '~/constants/addresses'
import { CHAIN_INFO, SupportedChainId } from '~/constants/chains'
import {
  DISTRIBUTOR_FEE_MAX_DECIMALS,
  PERCENTAGE_SCALE,
  MIN_DISTRIBUTOR_FEE,
  MAX_DISTRIBUTOR_FEE,
  SPONSORSHIP_THRESHOLD,
  SPLIT_RECIPIENT_MAX_DECIMALS,
} from '~/constants/splits'
import { useAppSelector } from '~/hooks/redux'
import { useCreateLiquidSplit } from '~/hooks/useLiquidSplitActions'
import {
  SplitForm,
  useLookupSplit,
  useCreateSplitV2,
  useCreateSplit,
  useLookupSplitV2,
} from '~/hooks/useSplitAction'
import { selectWeb3Chain } from '~/store/splitsSlice'
import { IRecipient, ISplitType } from '~/types'
import { displayPercentage, getNativeTokenSymbol } from '~/utils/display'
import {
  hashSplitV2,
  addSponsorshipRecipient,
  hashSplitV1,
  getDefaultDistributionFee,
  getSplitV2Version,
} from '~/utils/splits'

const FORM_DEFAULT_VALUES = {
  recipients: Array(2).fill(EMPTY_RECIPIENT),
  controller: ADDRESS_ZERO,
}

export default function NewSplit(): JSX.Element {
  const searchParams = useSearchParams()
  const isLiquidSplit = searchParams?.get('type') === 'liquid'

  const chain = useAppSelector(selectWeb3Chain)
  return (
    <OneColumnLayout narrow>
      <div className="space-y-12">
        <NewContractHeader
          type={isLiquidSplit ? 'Liquid Split' : 'Split'}
          description={
            <div className="text-sm">
              {isLiquidSplit && 'Liquid'} Split is a payable smart contract that
              splits all incoming {getNativeTokenSymbol(chain)} & ERC20 tokens
              among the recipients according to{' '}
              {isLiquidSplit ? 'NFT' : 'ownership'} shares. Recipients can be
              any valid address, including other Splits contracts.{' '}
              <Link
                path={'https://github.com/0xSplits/protocol'}
                underline
                newTab
              >
                Learn more
              </Link>
            </div>
          }
        />
        <div className="space-y-6">
          {isLiquidSplit &&
          chain &&
          !CHAIN_INFO[chain.id].supportsLiquidSplits ? (
            <Message>
              <p className="text-sm">
                Sorry, Liquid Split is not supported on this network at this
                time.
              </p>
            </Message>
          ) : !chain?.id || SPLITS_V2_SUPPORTED_CHAIN_IDS.includes(chain.id) ? (
            <CreateSplitV2Form />
          ) : (
            <CreateSplitForm />
          )}
        </div>
      </div>
    </OneColumnLayout>
  )
}

// todo: clean this up after all chains are moved to v2
const CreateSplitV2Form = () => {
  const searchParams = useSearchParams()

  const version = getSplitV2Version(searchParams?.get('type'))

  const chain = useAppSelector(selectWeb3Chain)

  const { createSplit, isProcessing, isCreated } = useCreateSplitV2(version)
  const {
    createLiquidSplit,
    isProcessing: isProcessingLiquidSplit,
    isCreated: isLiquidSplitCreated,
  } = useCreateLiquidSplit()
  const { isLoading, splitIds, lookupSplit } = useLookupSplitV2(version)

  const defaultDistributionFee = getDefaultDistributionFee(chain?.id, 2)

  const {
    control,
    handleSubmit,
    watch,
    setValue,
    setError,
    formState: { errors },
  } = useForm<SplitForm>({
    mode: 'onChange',
    defaultValues: {
      ...FORM_DEFAULT_VALUES,
      distributionFee: defaultDistributionFee,
      sponsorshipPercentage: 0,
    },
  })

  const { fields, append, remove, replace } = useFieldArray({
    name: 'recipients',
    control,
  })

  useEffect(() => {
    const routerAddresses = searchParams?.get('addresses')
    const routerAllocations = searchParams?.get('allocations')
    const routerDistributorFee = searchParams?.get('distributorFee')
    const routerController = searchParams?.get('controller')
    const routerSponsor = searchParams?.get('sponsor')

    if (routerController && routerController !== ADDRESS_ZERO) {
      setValue('controller', routerController)
    }
    if (routerSponsor && routerSponsor === 'false') {
      setValue('sponsorshipPercentage', 0)
    }

    let counter = 0
    const addressArray = routerAddresses?.split(',') ?? []
    const allocationArray = routerAllocations?.split(',') ?? []

    // eslint-disable-next-line no-loops/no-loops
    while (counter < addressArray.length || counter < allocationArray.length) {
      if (counter > 1) {
        append({
          address: counter < addressArray.length ? addressArray[counter] : '',
          ownership:
            counter < allocationArray.length
              ? parseFloat(allocationArray[counter]) / 10000
              : 0,
        })
      } else {
        if (counter < addressArray.length)
          setValue(`recipients.${counter}.address`, addressArray[counter])

        if (counter < allocationArray.length)
          setValue(
            `recipients.${counter}.ownership`,
            parseFloat(allocationArray[counter]) / 10000,
          )
      }

      counter += 1
    }

    if (routerDistributorFee) {
      const fee = parseFloat(routerDistributorFee) / 10000
      if (!isNaN(fee)) {
        setValue('distributionFee', round(fee, DISTRIBUTOR_FEE_MAX_DECIMALS))
      }
    }
  }, [append, setValue, chain?.id, searchParams])

  const recipients = watch('recipients')
  const controller = watch('controller')
  const sponsorshipPercentage = watch('sponsorshipPercentage')

  const totalAllocated = sumBy(recipients, (r) => r.ownership || 0)
  const distributionFee = round(
    watch('distributionFee'),
    DISTRIBUTOR_FEE_MAX_DECIMALS,
  )
  const isControllerValid = isAddress(controller)

  const isLiquidSplit = searchParams?.get('type') === 'liquid'
  const splitType: ISplitType = isLiquidSplit
    ? 'liquid'
    : controller === ADDRESS_ZERO || !isControllerValid
      ? 'immutable'
      : 'mutable'

  const isRecipientsValid =
    !recipients.some(
      (r) =>
        isEmpty(r.address) ||
        !isAddress(r.address) ||
        r.ownership === undefined ||
        r.ownership === 0,
    ) &&
    isEmpty(errors) &&
    fields.length >= 1 &&
    round(totalAllocated, SPLIT_RECIPIENT_MAX_DECIMALS) === 100

  const validRecipients = (isRecipientsValid &&
    new Set(recipients).size === recipients.length &&
    recipients) as IRecipient[]

  const recipientsWithSponsorship =
    validRecipients && sponsorshipPercentage
      ? addSponsorshipRecipient(
          validRecipients,
          isLiquidSplit,
          sponsorshipPercentage,
        )
      : validRecipients

  const numRecipients = recipientsWithSponsorship
    ? recipientsWithSponsorship.length
    : 2

  const isDistributionFeeValid =
    distributionFee >= MIN_DISTRIBUTOR_FEE &&
    distributionFee <= MAX_DISTRIBUTOR_FEE

  const recipientAddresses = recipientsWithSponsorship
    ? recipientsWithSponsorship.map((r) => r.address)
    : []
  const recipientAllocations = recipientsWithSponsorship
    ? recipientsWithSponsorship.map((r) => r.ownership)
    : []

  const formattedDistributionFee =
    round(Number(PERCENTAGE_SCALE) * distributionFee) / 100

  const formatedAllocations = recipientAllocations.map((p) =>
    BigInt(round(Number(PERCENTAGE_SCALE) * p) / 100),
  )

  const totalAllocations =
    formatedAllocations.length > 0
      ? formatedAllocations.reduce((a, b) => a + b)
      : BigInt(0)

  const splitHash =
    recipientsWithSponsorship &&
    isDistributionFeeValid &&
    hashSplitV2(
      recipientAddresses,
      formatedAllocations,
      totalAllocations,
      formattedDistributionFee,
    )

  const validSplit =
    isControllerValid && isRecipientsValid && isDistributionFeeValid

  useEffect(() => {
    if (!splitHash) return
    if (isLoading(splitHash)) return
    if (!isControllerValid) return

    lookupSplit(
      splitHash,
      getAddress(controller),
      recipientAddresses,
      recipientAllocations,
      distributionFee,
    )
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [
    splitHash,
    isLoading,
    splitIds,
    lookupSplit,
    controller,
    isControllerValid,
  ])

  const onSubmit = useCallback(
    (data: SplitForm) => {
      if (!recipientsWithSponsorship) throw new Error('Recipients not defined')
      if (splitType === 'liquid') {
        createLiquidSplit(recipientsWithSponsorship, distributionFee)
      } else {
        createSplit(recipientsWithSponsorship, distributionFee, data.controller)
      }
    },
    [
      recipientsWithSponsorship,
      splitType,
      createLiquidSplit,
      distributionFee,
      createSplit,
    ],
  )

  // Disabled after a create so a second click doesn't deploy a duplicate.
  const isCreateButtonEnabled =
    validSplit && !isCreated && !isLiquidSplitCreated

  return (
    <form
      onSubmit={handleSubmit(onSubmit)}
      autoComplete={'off'}
      spellCheck="false"
      className="space-y-12 rounded-3xl bg-white p-6 dark:bg-black"
    >
      <SplitRecipientsSetter
        fields={fields}
        recipients={recipients}
        totalAllocated={totalAllocated}
        control={control}
        splitType={splitType}
        append={append}
        remove={remove}
        replace={replace}
        setValue={setValue}
        setError={setError}
      />
      <div className="space-y-0.5">
        {!isLiquidSplit && (
          <InputRow
            label="Controller"
            className="rounded-t-xl"
            tooltip="If set, this account can modify the Split after it's been created"
            input={
              <ControllerSelector
                control={control}
                inputName={'controller'}
                setValue={setValue}
                setError={setError}
                className="rounded-tr-xl"
              />
            }
          />
        )}
        <InputRow
          label="Distribution bounty"
          tooltip={`Offer a bounty so third parties distribute balances. If disabled, each balance must be manually distributed.`}
          className={isLiquidSplit ? 'rounded-t-xl' : undefined}
          input={
            <DistributorFeeSection
              className={isLiquidSplit ? 'rounded-tr-xl' : undefined}
              inputName={'distributionFee'}
              numRecipients={numRecipients}
              setValue={setValue}
              control={control}
            />
          }
        />
        <InputRow
          label="Sponsor the protocol"
          className="rounded-b-xl"
          tooltip="Publicly support us by donating part of this Split's earnings to our team"
          input={<SponsorSelector setValue={setValue} control={control} />}
        />
      </div>
      <div className="space-y-4">
        <TransactionButton
          fullWidth
          chainId={chain!.id}
          isDisabled={!isCreateButtonEnabled}
          onClick={() => handleSubmit(onSubmit)}
          type={'submit'}
          isLoading={isProcessing || isProcessingLiquidSplit}
        >
          {`${splitType === 'liquid' ? 'Create Liquid Split' : 'Create Split'}`}
        </TransactionButton>
        {!isLiquidSplit && splitHash && splitIds(splitHash) && validSplit && (
          <PredictedAddressSection
            chainId={chain!.id}
            predictedAddress={splitIds(splitHash).splitId}
            splitExists={splitIds(splitHash).exists}
          />
        )}
      </div>
    </form>
  )
}

const CreateSplitForm = () => {
  const searchParams = useSearchParams()

  const chain = useAppSelector(selectWeb3Chain)

  const { createSplit, isProcessing, isCreated } = useCreateSplit()
  const {
    createLiquidSplit,
    isProcessing: isProcessingLiquidSplit,
    isCreated: isLiquidSplitCreated,
  } = useCreateLiquidSplit()
  const { isLoading, splitIds, lookupSplit } = useLookupSplit()

  const defaultDistributionFee = getDefaultDistributionFee(chain?.id, 2)

  const {
    control,
    handleSubmit,
    watch,
    setValue,
    setError,
    formState: { errors },
  } = useForm<SplitForm>({
    mode: 'onChange',
    defaultValues: {
      ...FORM_DEFAULT_VALUES,
      distributionFee: defaultDistributionFee,
      sponsorshipPercentage: 0,
    },
  })

  const { fields, append, remove, replace } = useFieldArray({
    name: 'recipients',
    control,
  })

  useEffect(() => {
    const routerAddresses = searchParams?.get('addresses')
    const routerAllocations = searchParams?.get('allocations')
    const routerDistributorFee = searchParams?.get('distributorFee')
    const routerController = searchParams?.get('controller')
    const routerSponsor = searchParams?.get('sponsor')

    if (routerController && routerController !== ADDRESS_ZERO) {
      setValue('controller', routerController)
    }
    if (routerSponsor && routerSponsor === 'false') {
      setValue('sponsorshipPercentage', 0)
    }

    let counter = 0
    const addressArray = routerAddresses?.split(',') ?? []
    const allocationArray = routerAllocations?.split(',') ?? []

    // eslint-disable-next-line no-loops/no-loops
    while (counter < addressArray.length || counter < allocationArray.length) {
      if (counter > 1) {
        append({
          address: counter < addressArray.length ? addressArray[counter] : '',
          ownership:
            counter < allocationArray.length
              ? parseFloat(allocationArray[counter]) / 10000
              : 0,
        })
      } else {
        if (counter < addressArray.length)
          setValue(`recipients.${counter}.address`, addressArray[counter])

        if (counter < allocationArray.length)
          setValue(
            `recipients.${counter}.ownership`,
            parseFloat(allocationArray[counter]) / 10000,
          )
      }

      counter += 1
    }

    if (routerDistributorFee) {
      const fee = parseFloat(routerDistributorFee) / 10000
      if (!isNaN(fee)) {
        setValue('distributionFee', round(fee, DISTRIBUTOR_FEE_MAX_DECIMALS))
      }
    }
  }, [append, setValue, chain?.id, searchParams])

  const recipients = watch('recipients')
  const controller = watch('controller')
  const sponsorshipPercentage = watch('sponsorshipPercentage')

  const totalAllocated = sumBy(recipients, (r) => r.ownership || 0)
  const distributionFee = round(
    watch('distributionFee'),
    DISTRIBUTOR_FEE_MAX_DECIMALS,
  )
  const isControllerValid = isAddress(controller)

  const isLiquidSplit = searchParams?.get('type') === 'liquid'
  const splitType: ISplitType = isLiquidSplit
    ? 'liquid'
    : controller === ADDRESS_ZERO || !isControllerValid
      ? 'immutable'
      : 'mutable'

  const isRecipientsValid =
    !recipients.some(
      (r) =>
        isEmpty(r.address) ||
        !isAddress(r.address) ||
        r.ownership === undefined ||
        r.ownership === 0,
    ) &&
    isEmpty(errors) &&
    fields.length >= 2 &&
    round(totalAllocated, SPLIT_RECIPIENT_MAX_DECIMALS) === 100

  const sortedRecipients = (isRecipientsValid &&
    new Set(recipients).size === recipients.length &&
    sortBy(recipients, (r) => r.address.toLowerCase())) as IRecipient[]

  const recipientsWithSponsorship =
    sortedRecipients && sponsorshipPercentage
      ? sortBy(
          addSponsorshipRecipient(
            sortedRecipients,
            isLiquidSplit,
            sponsorshipPercentage,
          ),
          (r) => r.address.toLowerCase(),
        )
      : sortedRecipients

  const numRecipients = recipientsWithSponsorship
    ? recipientsWithSponsorship.length
    : 2
  const isDistributionFeeValid =
    distributionFee >= MIN_DISTRIBUTOR_FEE &&
    distributionFee <= MAX_DISTRIBUTOR_FEE

  const sortedAddresses = recipientsWithSponsorship
    ? recipientsWithSponsorship.map((r) => r.address)
    : []
  const sortedPercentAllocations = recipientsWithSponsorship
    ? recipientsWithSponsorship.map((r) => r.ownership)
    : []

  const formattedDistributionFee =
    round(Number(PERCENTAGE_SCALE) * distributionFee) / 100
  const splitHash =
    recipientsWithSponsorship &&
    isDistributionFeeValid &&
    hashSplitV1(
      sortedAddresses,
      sortedPercentAllocations.map(
        (p) => round(Number(PERCENTAGE_SCALE) * p) / 100,
      ),
      formattedDistributionFee,
    )
  const validSplit =
    isControllerValid &&
    isRecipientsValid &&
    isDistributionFeeValid &&
    (controller !== ADDRESS_ZERO ||
      (splitHash && !isLoading(splitHash) && !splitIds(splitHash)?.exists))
  useEffect(() => {
    if (!splitHash) return
    if (splitIds(splitHash) !== undefined || isLoading(splitHash)) return

    lookupSplit(
      splitHash,
      sortedAddresses,
      sortedPercentAllocations,
      distributionFee,
    )
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [splitHash, isLoading, splitIds, lookupSplit])

  const onSubmit = useCallback(
    (data: SplitForm) => {
      if (!recipientsWithSponsorship) throw new Error('Recipients not defined')
      if (splitType === 'liquid') {
        createLiquidSplit(recipientsWithSponsorship, distributionFee)
      } else {
        createSplit(recipientsWithSponsorship, distributionFee, data.controller)
      }
    },
    [
      recipientsWithSponsorship,
      splitType,
      createLiquidSplit,
      distributionFee,
      createSplit,
    ],
  )

  // Disabled after a create so a second click doesn't deploy a duplicate.
  const isCreateButtonEnabled =
    validSplit && !isCreated && !isLiquidSplitCreated

  return (
    <form
      onSubmit={handleSubmit(onSubmit)}
      autoComplete={'off'}
      spellCheck="false"
      className="space-y-12 rounded-3xl bg-white p-6 dark:bg-black"
    >
      <SplitRecipientsSetter
        fields={fields}
        recipients={recipients}
        totalAllocated={totalAllocated}
        control={control}
        splitType={splitType}
        append={append}
        remove={remove}
        replace={replace}
        setValue={setValue}
        setError={setError}
      />
      <Group>
        <>
          {!isLiquidSplit && (
            <InputRow
              label="Controller"
              tooltip="If set, this account can modify the Split after it's been created"
              input={
                <ControllerSelector
                  control={control}
                  inputName={'controller'}
                  setValue={setValue}
                  setError={setError}
                />
              }
            />
          )}
          <InputRow
            label="Distribution bounty"
            tooltip={`Offer a bounty so third parties distribute balances. If disabled, each balance must be manually distributed.`}
            input={
              <DistributorFeeSection
                className={isLiquidSplit ? 'rounded-tr-xl' : undefined}
                inputName={'distributionFee'}
                numRecipients={numRecipients}
                setValue={setValue}
                control={control}
              />
            }
          />
          <InputRow
            label="Sponsor the protocol"
            tooltip="Publicly support us by donating part of this Split's earnings to our team"
            input={<SponsorSelector setValue={setValue} control={control} />}
          />
        </>
      </Group>
      <div className="space-y-4">
        <TransactionButton
          fullWidth
          chainId={chain!.id}
          isDisabled={!isCreateButtonEnabled}
          onClick={() => handleSubmit(onSubmit)}
          type={'submit'}
          isLoading={isProcessing || isProcessingLiquidSplit}
        >
          {`${splitType === 'liquid' ? 'Create Liquid Split' : 'Create Split'}`}
        </TransactionButton>
        {controller === ADDRESS_ZERO &&
          splitHash &&
          splitIds(splitHash) &&
          validSplit && (
            <PredictedAddressSection
              predictedAddress={splitIds(splitHash).splitId}
              splitExists={splitIds(splitHash).exists}
              chainId={chain!.id}
            />
          )}
      </div>
    </form>
  )
}

function PredictedAddressSection({
  chainId,
  predictedAddress,
  splitExists,
}: {
  chainId: SupportedChainId
  predictedAddress: string
  splitExists?: boolean // TODO: Remove, may not be possble anymore
}) {
  return (
    <div>
      <Collapsible defaultOpen={false}>
        <div className="flex justify-center">
          <CollapsibleTrigger className="text-sm font-medium">
            View Split address
          </CollapsibleTrigger>
        </div>
        <CollapsibleContent>
          <div className="text-center text-sm text-gray-500">
            {splitExists ? (
              <>
                <div className="my-2">
                  An identical Split already exists at the below address and
                  Splits are designed to be reused. Please use the existing
                  Split instead of creating an identical one.
                </div>
                <div>{predictedAddress}</div>
                <div className="my-2">
                  <Link path={`/accounts/${predictedAddress}`}>
                    View &rarr;
                  </Link>
                </div>
              </>
            ) : (
              <>
                <div>{predictedAddress}</div>
                <div className="mt-1">
                  This is the address at which your Split will be deployed on{' '}
                  {CHAIN_INFO[chainId].label}.
                </div>
                <div className="mt-1 font-bold">
                  Caution: Changing any of the settings on this page will update
                  this address. Send funds only after finalizing settings to
                  avoid losing them.
                </div>
              </>
            )}
          </div>
        </CollapsibleContent>
      </Collapsible>
    </div>
  )
}

const SponsorSelector = ({
  control,
  setValue,
}: {
  control: Control<SplitForm>
  setValue: UseFormSetValue<SplitForm>
}): JSX.Element => {
  const DEFAULT_SPONSORSHIP = 0

  return (
    <NumberSelectInput
      control={control}
      inputName="sponsorshipPercentage"
      defaultVal={DEFAULT_SPONSORSHIP}
      setValue={setValue}
      className="rounded-br-xl"
      options={[
        {
          value: 1,

          display: () => (
            <div className="flex items-center space-x-1.5">
              <div>Yes, 1% of earnings</div>
              <SponsorLabel amount={displayPercentage(10000, 1)} />
            </div>
          ),
        },
        {
          value: 0,

          display: () => <div>No, opt-out of sponsorship</div>,
        },
      ]}
      decimalScale={2}
      hideSelectedValue={false}
      placeholder={'Select Sponsorship'}
      suffix={'%'}
      minVal={SPONSORSHIP_THRESHOLD}
      maxVal={99.99}
    />
  )
}
