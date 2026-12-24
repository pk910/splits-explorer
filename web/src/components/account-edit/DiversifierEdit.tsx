import React, { useCallback, useEffect } from 'react'

import { InformationCircleIcon } from '@heroicons/react/20/solid'
import { round, sumBy } from 'lodash'
import {
  Control,
  FieldArrayWithId,
  UseFieldArrayAppend,
  UseFieldArrayRemove,
  UseFormSetError,
  UseFormSetValue,
  useFieldArray,
  useForm,
} from 'react-hook-form'
import { toast } from 'sonner'
import { isAddress } from 'viem'

import Group, { GroupButton, GroupHeader } from '~/components/Group'
import {
  DiversifierOutputTokenSelector,
  PASS_THROUGH_TOKEN_ADDRESS,
} from '~/components/SwapperDisplay'
import Tooltip from '~/components/Tooltip'
import AddressInput from '~/components/inputs/AddressInput'
import InputRow from '~/components/inputs/InputRow'
import NumberInput from '~/components/inputs/NumberInput'
import TransactionButton from '~/components/wallet/TransactionButton'
import { ADDRESS_ZERO } from '~/constants/addresses'
import {
  MAX_SPLIT_OWNERSHIP,
  MIN_SPLIT_OWNERSHIP,
  SPLIT_RECIPIENT_MAX_DECIMALS,
} from '~/constants/splits'
import { useAppSelector } from '~/hooks/redux'
import {
  EditDiversifierConfig,
  useDiversifierEdit,
} from '~/hooks/useTemplateAction'
import { selectAccount, selectAccounts } from '~/store/splitsSlice'
import { IAccount, ISwapper } from '~/types'
import { validatePassThroughWallet, validateSplit } from '~/utils/account'
import { getAddress, shortenAddress } from '~/utils/addresses'
import { getPercentFromBigNumbers } from '~/utils/numbers'
import { sortRecipients } from '~/utils/splits'
import { getAccountsAndPercentAllocations } from '~/utils/splits'
export const EDIT_DIVERSIFIER_EMPTY_RECIPIENT = {
  ownership: undefined,
  outputToken: PASS_THROUGH_TOKEN_ADDRESS,
  beneficiary: '',
}

export type EditDiversifierFormType = {
  recipients: {
    swapperAddress?: string
    ownership: number | undefined
    outputToken: string
    beneficiary: string
  }[]
}

export default function EditDiversifier({
  account,
}: {
  account: IAccount
}): JSX.Element {
  const passThroughWallet = validatePassThroughWallet(
    useAppSelector((state) =>
      selectAccount(state, account.address, account.chainId),
    ),
  )
  if (!passThroughWallet)
    throw new Error(`Invalid address for diversifier edit: ${account.address}`)

  const split = validateSplit(
    useAppSelector((state) =>
      selectAccount(
        state,
        passThroughWallet.passThroughAccount,
        passThroughWallet.chainId,
      ),
    ),
  )
  if (!split)
    throw new Error(
      `Invalid address for diversifier split: ${account.address} - ${passThroughWallet.passThroughAccount}`,
    )

  const splitRecipientAddresses = split.recipients.map((recipient) => ({
    address: recipient.address,
    chainId: split.chainId,
  }))
  const splitRecipientAccounts = useAppSelector((state) =>
    selectAccounts(state, splitRecipientAddresses),
  )
  const swappers = splitRecipientAccounts.filter(
    (account) => account?.type === 'swapper',
  ) as ISwapper[]
  const sortedSplitRecipients = sortRecipients(split.recipients, undefined)

  const { editDiversifier, isProcessing } = useDiversifierEdit(account.address)

  const { control, handleSubmit, setValue, setError, watch } =
    useForm<EditDiversifierFormType>({
      mode: 'onChange',
      defaultValues: {
        recipients: sortedSplitRecipients.map((recipient) => {
          const recipientSwappers = swappers.filter(
            (swapper) => recipient.address === swapper.address,
          )
          return {
            swapperAddress:
              recipientSwappers.length > 0
                ? recipientSwappers[0].address
                : undefined,
            ownership: getPercentFromBigNumbers(
              BigInt(recipient.ownership),
              BigInt(split.totalOwnership),
              0,
            ),
            outputToken:
              recipientSwappers.length > 0
                ? recipientSwappers[0].tokenToBeneficiary
                : PASS_THROUGH_TOKEN_ADDRESS,
            beneficiary:
              recipientSwappers.length > 0
                ? recipientSwappers[0].beneficiary
                : recipient.address,
          }
        }),
      },
    })

  const {
    fields: recipientFields,
    append: addRecipient,
    remove: removeRecipient,
  } = useFieldArray({
    control,
    name: 'recipients',
  })

  const onSubmit = useCallback(
    (data: EditDiversifierFormType) => {
      const swapperEdits: EditDiversifierConfig['swapperEdits'] = []
      const splitEdits: EditDiversifierConfig['splitEdits'] = {
        address: split.address,
        distributorFeePercent: getPercentFromBigNumbers(
          BigInt(split.distributorFee),
          BigInt(split.totalOwnership),
          0,
        ),
        recipients: [],
      }

      const [originalAddresses, originalPercentAllocations] =
        getAccountsAndPercentAllocations(split.recipients, true)
      const [newAddresses, newPercentAllocations] =
        getAccountsAndPercentAllocations(
          data.recipients.map((recipient) => {
            if (!recipient.ownership) throw new Error('Ownership required')
            return {
              address: getAddress(
                recipient.swapperAddress ?? recipient.beneficiary,
              ),
              ownership: recipient.ownership,
            }
          }),
          true,
        )

      data.recipients.map((recipient) => {
        const swapperMatches = swappers.filter(
          (swapper) => swapper.address === recipient.swapperAddress,
        )
        if (swapperMatches.length > 0) {
          const swapper = swapperMatches[0]
          const newOutputToken =
            swapper.tokenToBeneficiary !== recipient.outputToken
              ? getAddress(recipient.outputToken)
              : undefined
          const newBeneficiary =
            swapper.beneficiary !== recipient.beneficiary
              ? getAddress(recipient.beneficiary)
              : undefined

          if (newOutputToken || newBeneficiary) {
            swapperEdits.push({
              address: swapper.address,
              newOutputToken,
              newBeneficiary,
            })
          }
        }
      })

      const addressesMatch =
        originalAddresses.length === newAddresses.length &&
        originalAddresses.every(
          (address, index) => address === newAddresses[index],
        )
      const percentsMatch =
        originalPercentAllocations.length === newPercentAllocations.length &&
        originalPercentAllocations.every((percentAllocation, index) => {
          const originalPercent = getPercentFromBigNumbers(
            BigInt(percentAllocation),
            BigInt(split.totalOwnership),
            0,
          )
          return originalPercent === newPercentAllocations[index]
        })
      if (!addressesMatch || !percentsMatch) {
        splitEdits.recipients.push(
          ...newAddresses.map((address, index) => {
            return {
              address,
              ownership: newPercentAllocations[index],
            }
          }),
        )
      }

      if (swapperEdits.length === 0 && splitEdits.recipients.length === 0) {
        toast.error('No edits detected')
        return
      }

      editDiversifier({
        swapperEdits,
        splitEdits: splitEdits.recipients.length > 0 ? splitEdits : undefined,
      })
    },
    [split, swappers, editDiversifier],
  )

  const recipients = watch('recipients')
  const totalAllocated = sumBy(recipients, (r) => r.ownership || 0)
  const isValidRecipients =
    recipients.reduce((acc, recipient) => {
      if (!recipient.beneficiary || !isAddress(recipient.beneficiary))
        return false

      if (!recipient.ownership) return false

      if (
        !recipient.outputToken ||
        (recipient.outputToken !== PASS_THROUGH_TOKEN_ADDRESS &&
          !isAddress(recipient.outputToken))
      )
        return false

      return acc
    }, true) && round(totalAllocated, SPLIT_RECIPIENT_MAX_DECIMALS) === 100

  const isValidDiversifier = isValidRecipients

  return (
    <form
      onSubmit={handleSubmit(onSubmit)}
      className="space-y-10 md:space-y-14"
    >
      <DiversifierRecipients
        control={control}
        recipientFields={recipientFields}
        setValue={setValue}
        setError={setError}
        addRecipient={addRecipient}
        removeRecipient={removeRecipient}
      />
      <div className={'space-y-6'}>
        <TransactionButton
          fullWidth
          chainId={account.chainId}
          isDisabled={!isValidDiversifier}
          onClick={() => handleSubmit(onSubmit)}
          type={'submit'}
          isLoading={isProcessing}
        >
          Update Diversifier
        </TransactionButton>
      </div>
    </form>
  )
}

const DiversifierRecipients = ({
  control,
  recipientFields,
  setValue,
  setError,
  addRecipient,
  removeRecipient,
}: {
  control: Control<EditDiversifierFormType>
  recipientFields: FieldArrayWithId<
    EditDiversifierFormType,
    'recipients',
    'id'
  >[]
  setValue: UseFormSetValue<EditDiversifierFormType>
  setError: UseFormSetError<EditDiversifierFormType>
  addRecipient: UseFieldArrayAppend<EditDiversifierFormType, 'recipients'>
  removeRecipient: UseFieldArrayRemove
}): JSX.Element => {
  useEffect(() => {
    if (recipientFields.length < 2)
      addRecipient(EDIT_DIVERSIFIER_EMPTY_RECIPIENT, { shouldFocus: false })
  }, [addRecipient, recipientFields.length])

  return (
    <div className="space-y-8">
      {recipientFields.map((recipient, index) => {
        return (
          <Group key={recipient.id}>
            <GroupHeader
              isRemovable={index !== 0}
              buttonProps={{
                onClick: () => removeRecipient(index),
              }}
            >
              <>Destination {index + 1}</>
            </GroupHeader>
            <RecipientOptions
              control={control}
              recipientIndex={index}
              setValue={setValue}
              setError={setError}
              isSwapper={!!recipient.swapperAddress}
            />
          </Group>
        )
      })}
      <Group>
        <GroupButton
          variant="secondary"
          type="button"
          onClick={() => addRecipient(EDIT_DIVERSIFIER_EMPTY_RECIPIENT)}
        >
          Add Destination
        </GroupButton>
      </Group>
    </div>
  )
}

export const RecipientOptions = ({
  control,
  recipientIndex,
  setValue,
  setError,
  isSwapper,
}: {
  control: Control<EditDiversifierFormType>
  recipientIndex: number
  setValue: UseFormSetValue<EditDiversifierFormType>
  setError: UseFormSetError<EditDiversifierFormType>
  isSwapper: boolean
}): JSX.Element => {
  return (
    <>
      <InputRow
        label={'Share of income'}
        tooltip="The amount of total earnings that will be swapped into the output token"
        input={
          <NumberInput
            control={control}
            inputName={`recipients.${recipientIndex}.ownership`}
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
          <div className="flex items-center space-x-2">
            <div className="flex-grow">
              <DiversifierOutputTokenSelector
                control={control}
                inputName={`recipients.${recipientIndex}.outputToken`}
                setValue={setValue}
                setError={setError}
                isDisabled={!isSwapper}
              />
            </div>
            {!isSwapper && (
              <Tooltip
                content={
                  'Please create a new Swapper and then paste the address as the beneficiary'
                }
              >
                <InformationCircleIcon className="mr-3 w-4" />
              </Tooltip>
            )}
          </div>
        }
      />
      <InputRow
        label={'Beneficiary'}
        tooltip="This account will receive the output token"
        input={
          <AddressInput
            control={control}
            inputName={`recipients.${recipientIndex}.beneficiary`}
            placeholder={shortenAddress(ADDRESS_ZERO)}
            setValue={setValue}
            setError={setError}
          />
        }
      />
    </>
  )
}
