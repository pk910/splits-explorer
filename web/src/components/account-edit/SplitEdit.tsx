import React, { useCallback } from 'react'

import { round, sumBy, sortBy, isEmpty } from 'lodash'
import { useForm, useFieldArray } from 'react-hook-form'
import { toast } from 'sonner'
import { isAddress } from 'viem'

import InputRow from '~/components/inputs/InputRow'
import DistributorFeeSection from '~/components/split-editor/DistributorFeeSection'
import SplitRecipientsSetter from '~/components/split-editor/SplitRecipientsSetter'
import TransactionButton from '~/components/wallet/TransactionButton'
import {
  DISTRIBUTOR_FEE_MAX_DECIMALS,
  MIN_DISTRIBUTOR_FEE,
  MAX_DISTRIBUTOR_FEE,
  SPLIT_RECIPIENT_MAX_DECIMALS,
  PERCENTAGE_SCALE,
} from '~/constants/splits'
import { useAppSelector } from '~/hooks/redux'
import {
  useUpdateSplit,
  SplitForm,
  useUpdateSplitV2,
} from '~/hooks/useSplitAction'
import { selectAccount, selectWeb3ConnectedAddress } from '~/store/splitsSlice'
import { IAccount, IRecipient } from '~/types'
import { validateSplit } from '~/utils/account'
import { getBigNumberFromDecimal } from '~/utils/numbers'
import {
  hashSplitV1,
  hashSplitV2,
  sortRecipients,
  splitHash,
} from '~/utils/splits'

const formatRecipients: (
  arg0: IRecipient[],
  arg1: number,
  arg2: number,
) => IRecipient[] = (recipients, roundPrecision, totalOwnership) => {
  return recipients.map((recipient) => {
    return {
      ...recipient,
      ownership: round(
        (recipient.ownership / totalOwnership) * 100,
        roundPrecision,
      ),
    }
  })
}

export default function SplitEdit({
  account,
}: {
  account: IAccount
}): JSX.Element {
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)

  const { updateSplit, isProcessing } = useUpdateSplit()
  const { updateSplitV2, isProcessing: isProcessingV2 } = useUpdateSplitV2()
  const existingSplit = validateSplit(
    useAppSelector((state) =>
      selectAccount(state, account.address, account.chainId),
    ),
  )
  if (!existingSplit)
    throw new Error(`Invalid address for split edit: ${account.address}`)

  const sortedExistingRecipients = sortRecipients(
    existingSplit.recipients,
    connectedAddress,
  )
  const defaultTableRecipients = formatRecipients(
    sortedExistingRecipients,
    SPLIT_RECIPIENT_MAX_DECIMALS,
    existingSplit.totalOwnership,
  )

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
      split: account.address,
      recipients: defaultTableRecipients,
      distributionFee:
        existingSplit.distributorFee / 10 ** DISTRIBUTOR_FEE_MAX_DECIMALS,
    },
  })
  const { fields, append, remove, replace } = useFieldArray({
    name: 'recipients',
    control,
  })

  const recipients = watch('recipients')
  const totalAllocated = sumBy(recipients, (r) => r.ownership || 0)
  const distributionFee = round(
    watch('distributionFee'),
    DISTRIBUTOR_FEE_MAX_DECIMALS,
  )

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

  const sortedRecipients = (isRecipientsValid &&
    new Set(recipients).size === recipients.length &&
    sortBy(recipients, (r) => r.address.toLowerCase())) as IRecipient[]

  const numRecipients = sortedRecipients ? sortedRecipients.length : 2
  const isDistributionFeeValid =
    distributionFee >= MIN_DISTRIBUTOR_FEE &&
    distributionFee <= MAX_DISTRIBUTOR_FEE

  const formattedDistributionFee =
    round(Number(PERCENTAGE_SCALE) * distributionFee) / 100

  const allocations =
    sortedRecipients &&
    sortedRecipients.map((val) =>
      getBigNumberFromDecimal(val.ownership, Number(PERCENTAGE_SCALE)),
    )

  const updatedSplitHash =
    sortedRecipients &&
    isDistributionFeeValid &&
    (existingSplit.type === 'split'
      ? hashSplitV1(
          sortedRecipients.map((r) => r.address),
          sortedRecipients.map(
            (r) => round(Number(PERCENTAGE_SCALE) * r.ownership) / 100,
          ),
          formattedDistributionFee,
        )
      : hashSplitV2(
          sortedRecipients.map((r) => r.address),
          sortedRecipients.map((val) =>
            getBigNumberFromDecimal(val.ownership, Number(PERCENTAGE_SCALE)),
          ),
          allocations && allocations.reduce((a, b) => a + b),
          formattedDistributionFee,
        ))

  const validSplit =
    isRecipientsValid &&
    isDistributionFeeValid &&
    updatedSplitHash &&
    splitHash(existingSplit) !== updatedSplitHash

  const onSubmit = useCallback(
    (data: SplitForm) => {
      if (connectedAddress !== existingSplit.controller) {
        toast.error('Only the controller can make edits')
        return
      }
      if (existingSplit.type === 'split') {
        updateSplit(data.split, sortedRecipients, distributionFee)
      } else {
        updateSplitV2(data.split, sortedRecipients, distributionFee)
      }
    },
    [
      connectedAddress,
      existingSplit.controller,
      updateSplit,
      updateSplitV2,
      existingSplit.type,
      distributionFee,
      sortedRecipients,
    ],
  )

  return (
    <>
      <form
        onSubmit={handleSubmit(onSubmit)}
        autoComplete={'off'}
        className="max-w-lg space-y-8"
      >
        <SplitRecipientsSetter
          fields={fields}
          recipients={recipients}
          totalAllocated={totalAllocated}
          control={control}
          append={append}
          remove={remove}
          replace={replace}
          setValue={setValue}
          setError={setError}
        />
        <InputRow
          label="Distribution bounty"
          tooltip={`Offer a bounty so third parties distribute balances. If disabled, each balance must be manually distributed.`}
          input={
            <DistributorFeeSection
              inputName={'distributionFee'}
              numRecipients={numRecipients}
              setValue={setValue}
              control={control}
            />
          }
        />
        <div className={'pt-2'}>
          <TransactionButton
            chainId={account.chainId}
            fullWidth
            variant={'default'}
            isDisabled={!validSplit}
            isLoading={isProcessing || isProcessingV2}
            onClick={() => handleSubmit(onSubmit)}
            type={'submit'}
          >
            Update Split
          </TransactionButton>
        </div>
      </form>
    </>
  )
}
