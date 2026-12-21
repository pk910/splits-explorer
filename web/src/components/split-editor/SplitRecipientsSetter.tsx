import React, { useEffect } from 'react'

import { round } from 'lodash'
import {
  Control,
  UseFormSetValue,
  UseFormSetError,
  FieldArrayWithId,
  UseFieldArrayAppend,
  UseFieldArrayReplace,
} from 'react-hook-form'

import Group, { GroupButton } from '~/components/Group'
import SplitAddressEntry from '~/components/split-editor/SplitAddressEntry'
import { SplitTableFooter } from '~/components/split-editor/SplitTableFooter'
import {
  LIQUID_RECIPIENT_MAX_DECIMALS,
  SPLIT_RECIPIENT_MAX_DECIMALS,
} from '~/constants/splits'
import { SplitForm } from '~/hooks/useSplitAction'
import { ISplitType } from '~/types'
export const EMPTY_RECIPIENT = { address: '', ownership: undefined }

const SplitRecipientsSetter = ({
  fields,
  recipients,
  totalAllocated,
  control,
  splitType,
  append,
  remove,
  replace,
  setValue,
  setError,
}: {
  fields: FieldArrayWithId<SplitForm>[]
  recipients: SplitForm['recipients']
  totalAllocated: number
  control: Control<SplitForm>
  splitType?: ISplitType
  append: UseFieldArrayAppend<SplitForm, 'recipients'>
  remove: (index?: number | number[]) => void
  replace: UseFieldArrayReplace<SplitForm, 'recipients'>
  setValue: UseFormSetValue<SplitForm>
  setError: UseFormSetError<SplitForm>
}): JSX.Element => {
  return (
    <div className="space-y-3">
      <div className="text-base font-medium">Recipients</div>
      <TableSetRecipients
        totalAllocated={totalAllocated}
        recipients={recipients}
        fields={fields}
        control={control}
        decimalScale={
          splitType === 'liquid'
            ? LIQUID_RECIPIENT_MAX_DECIMALS
            : SPLIT_RECIPIENT_MAX_DECIMALS
        }
        append={append}
        remove={remove}
        replace={replace}
        setValue={setValue}
        setError={setError}
      />
    </div>
  )
}

const TableSetRecipients = ({
  totalAllocated,
  recipients,
  fields,
  control,
  decimalScale,
  append,
  remove,
  replace,
  setValue,
  setError,
}: {
  totalAllocated: number
  recipients: SplitForm['recipients']
  fields: FieldArrayWithId<SplitForm>[]
  control: Control<SplitForm>
  decimalScale: number
  append: UseFieldArrayAppend<SplitForm, 'recipients'>
  remove: (index?: number | number[]) => void
  replace: UseFieldArrayReplace<SplitForm, 'recipients'>
  setValue: UseFormSetValue<SplitForm>
  setError: UseFormSetError<SplitForm>
}) => {
  useEffect(() => {
    if (fields.length < 1) append(EMPTY_RECIPIENT, { shouldFocus: false })
  }, [append, fields.length])

  const splitEvenly = () => {
    const num = fields.length
    const roundedSplit = round(100 / num, SPLIT_RECIPIENT_MAX_DECIMALS)
    const roundedSplitLeftover = round(
      100 - roundedSplit * num,
      SPLIT_RECIPIENT_MAX_DECIMALS,
    )
    fields.forEach((_, index) =>
      setValue(
        `recipients.${index}.ownership`,
        roundedSplit + (index == 0 ? roundedSplitLeftover : 0),
      ),
    )
  }

  const splitRemaining = () => {
    let totalOwnership = 0
    const emptyRowIndices: number[] = []
    recipients.forEach((recipient, index) => {
      if ([0, null, undefined].includes(recipient.ownership)) {
        emptyRowIndices.push(index)
      } else {
        totalOwnership += recipient.ownership ?? 0
      }
    })

    if (totalOwnership < 100) {
      const remainingOwnership = 100 - totalOwnership
      const roundedSplit = round(
        remainingOwnership / emptyRowIndices.length,
        SPLIT_RECIPIENT_MAX_DECIMALS,
      )
      const roundedSplitLeftover = round(
        remainingOwnership - roundedSplit * emptyRowIndices.length,
        SPLIT_RECIPIENT_MAX_DECIMALS,
      )
      emptyRowIndices.forEach((recipientIndex, index) => {
        setValue(
          `recipients.${recipientIndex}.ownership`,
          roundedSplit + (index === 0 ? roundedSplitLeftover : 0),
        )
      })
    }
  }

  const numRecipientsWithNoOwnership = recipients.reduce((acc, r) => {
    return acc + (r.ownership ? 0 : 1)
  }, 0)

  const totalAllocatedOwnership = recipients.reduce((acc, r) => {
    return round(
      acc + (r.ownership ? r.ownership : 0),
      SPLIT_RECIPIENT_MAX_DECIMALS,
    )
  }, 0)

  const menuOptions = [
    ...(numRecipientsWithNoOwnership !== 0 && totalAllocatedOwnership < 100
      ? [
          {
            title: 'Split remaining',
            onClick: splitRemaining,
          },
        ]
      : []),
    {
      title: 'Split evenly',
      onClick: splitEvenly,
    },
  ]

  return (
    <>
      <Group>
        <>
          {fields.map((field, index) => (
            <SplitAddressEntry
              key={field.id}
              index={index}
              control={control}
              decimalScale={decimalScale}
              setValue={setValue}
              setError={setError}
              remove={remove}
            />
          ))}
          <GroupButton onClick={() => append(EMPTY_RECIPIENT)}>
            Add recipient
          </GroupButton>
        </>
      </Group>
      <SplitTableFooter
        totalAllocated={totalAllocated}
        menuOptions={menuOptions}
        decimalScale={decimalScale}
        recipients={recipients}
        onReplaceRecipients={(newRecipients) => {
          replace(Array(newRecipients.length).fill(EMPTY_RECIPIENT))
          newRecipients.map((recipient, index) => {
            setValue(`recipients.${index}`, recipient)
          })
        }}
      />
    </>
  )
}

export default SplitRecipientsSetter
