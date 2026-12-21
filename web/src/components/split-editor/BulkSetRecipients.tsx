import React, { useRef, useState } from 'react'

import { ArrowUpTrayIcon, CheckCircleIcon } from '@heroicons/react/20/solid'
import { isEmpty, round } from 'lodash'
import { Controller, useForm } from 'react-hook-form'
import { readString } from 'react-papaparse'
import { usePromise } from 'react-use'
import { toast } from 'sonner'
import { isAddress } from 'viem'

import { Dialog, SplitsDialogContent } from '~/components/ui/dialog'
import { ADDRESS_ZERO } from '~/constants/addresses'
import { useLookupENS, hasENSDomain } from '~/hooks/useENS'
import { IRecipient } from '~/types'
import { getAddress, shortenAddress, shortenENS } from '~/utils/addresses'
import { countDecimals } from '~/utils/numbers'

type BulkUploadRecipientsForm = {
  bulkData: string
}

type ValidationError = {
  index: number
  message: string
}

const BulkSetRecipients = ({
  setIsModalOpen,
  recipients,
  decimalScale,
  onReplaceRecipients,
}: {
  setIsModalOpen: (arg0: boolean) => void
  recipients: IRecipient[]
  decimalScale: number
  onReplaceRecipients: (newRecipients: IRecipient[]) => void
}): JSX.Element => {
  const closeModal = () => {
    setIsModalOpen(false)
  }
  const inputRef = useRef(null)

  const {
    control,
    watch,
    setValue,
    resetField,
    formState: { dirtyFields },
  } = useForm<BulkUploadRecipientsForm>({
    mode: 'onChange',
    defaultValues: {
      bulkData: recipients
        .filter((recipient) => !!recipient.address)
        .map((recipient) => {
          return `${recipient.address}, ${recipient.ownership}`
        })
        .join('\n'),
    },
  })

  const bulkData = watch('bulkData')

  const mounted = usePromise()
  const [isValidating, setIsValidating] = useState<boolean>(false)
  const [validationErrors, setValidationErrors] = useState<ValidationError[]>(
    [],
  )
  const [isBulkDataVerified, setIsBulkDataVerified] = useState(false)

  const lookupENS = useLookupENS()

  const handleFileUpload = (
    event: React.ChangeEvent<HTMLInputElement>,
  ): void => {
    const file = event.target.files?.[0]
    const reader = new FileReader()
    reader.onloadstart = () => setIsValidating(true)
    reader.onloadend = function (e) {
      setValue(
        'bulkData',
        e.target?.result?.toString() ?? 'Error uploading file',
      )
      setIsValidating(false)
      setIsBulkDataVerified(false)
    }
    if (file) {
      reader.readAsText(file)
    }

    // this line will reset the input field so if you removed it you can re-add the same file
    event.target.value = ''
  }

  const validateData = async () => {
    const toastId = toast.loading('Validating...')

    // Toast loading spinner doesn't disappear if no async actions. I think because
    // it hasn't been rendered yet by the time we go to dismiss it, so it doesn't
    // actually get dismissed. This 1ms timeout ensures it will always be cleared properly.
    // Different library but I believe it's the same issue:
    // https://github.com/fkhadra/react-toastify/issues/371
    await new Promise((r) => setTimeout(r, 1))

    setIsValidating(true)
    setValidationErrors([])

    const dataToParse = bulkData.trim().replaceAll('\r\n', '\n')
    // The library uses callbacks for parsing. We wrap it in a Promise to handle
    // the asynchronous parsing in a more straightforward way.
    const parsedData = await new Promise<{
      data: Array<string>[]
      errors: Array<{ message: string }>
    }>((resolve) => {
      readString<Array<string>>(dataToParse, {
        worker: true,
        delimiter: '\n',
        complete: (results) => resolve(results),
      })
    })

    if (!isEmpty(parsedData.errors)) {
      toast.error(`Error parsing CSV: ${parsedData.errors[0].message}`, {
        id: toastId,
      })
      setIsValidating(false)
    } else {
      const parsedDataRecipients = parsedData.data.map(
        (dataEntry) =>
          ({
            ...(hasENSDomain(dataEntry[0])
              ? { ens: dataEntry[0] }
              : { address: dataEntry[0] }),
            ownership: Number(dataEntry[1]),
          }) as IRecipient,
      )
      const errors: {
        index: number
        message: string
      }[] = []
      let totalOwnership = 0
      const seenAddresses = new Set()
      await mounted(
        Promise.all(
          parsedDataRecipients.map(async (r, i) => {
            if (r.ens) {
              const address = await lookupENS(r.ens)
              if (address) {
                if (seenAddresses.has(address)) {
                  errors.push({
                    index: i,
                    message: `address ${shortenAddress(address)} (${shortenENS(
                      r.ens,
                    )}) cannot be used multiple times`,
                  })
                }
                r.address = address
                seenAddresses.add(r.address)
              } else {
                errors.push({
                  index: i,
                  message: 'invalid ENS',
                })
              }
            } else if (isAddress(r.address)) {
              r.address = getAddress(r.address)
              if (seenAddresses.has(r.address)) {
                errors.push({
                  index: i,
                  message: `address ${shortenAddress(
                    r.address,
                  )} cannot be used multiple times`,
                })
              }
              seenAddresses.add(r.address)
            } else {
              errors.push({
                index: i,
                message: 'invalid address',
              })
            }
            if (isNaN(r.ownership)) {
              errors.push({
                index: i,
                message: 'invalid ownership',
              })
            } else {
              if (r.ownership >= 100 || r.ownership <= 0) {
                errors.push({
                  index: i,
                  message: 'ownership must be between 0 and 100',
                })
              } else if (countDecimals(r.ownership) > decimalScale) {
                errors.push({
                  index: i,
                  message: `a max of ${decimalScale} decimal places is allowed`,
                })
              } else {
                r.ownership = round(r.ownership, decimalScale)
              }
              totalOwnership += r.ownership
            }
          }),
        ),
      )
      totalOwnership = round(totalOwnership, decimalScale)

      if (totalOwnership !== 100) {
        errors.push({
          index: parsedDataRecipients.length - 1,
          message: `total ownership must add up to 100, currently ${totalOwnership}`,
        })
      }

      setValidationErrors(errors)

      toast.dismiss(toastId)
      if (errors.length === 0) {
        setIsBulkDataVerified(true)
        onReplaceRecipients(parsedDataRecipients)
        setIsModalOpen(false)
      } else {
        setIsBulkDataVerified(false)
        resetField('bulkData', {
          defaultValue: bulkData,
        })
        setIsValidating(false)
      }
    }
  }

  return (
    <Dialog open onOpenChange={setIsModalOpen}>
      <SplitsDialogContent
        id="bulk-upload-dialog"
        title="Upload CSV"
        onClose={closeModal}
        largeWidth
        appButton={{
          text: 'Validate recipients',
          isDisabled: isValidating,
          isLoading: isValidating,
          onClick: validateData,
        }}
        footer={
          <div className="space-y-3">
            {isBulkDataVerified && !dirtyFields.bulkData && (
              <div className="flex items-center py-1 text-xs text-green-500">
                <CheckCircleIcon className="mr-1 h-4 w-4" />
                Valid recipients list
              </div>
            )}
            {validationErrors.length > 0 && (
              <ul
                className={
                  'max-h-24 space-y-0 overflow-y-scroll rounded border border-red-500 p-2 py-1 text-[10px] text-red-500'
                }
              >
                {validationErrors.map((errorData, index) => (
                  <li
                    className={'md:flex md:items-center md:space-x-1'}
                    key={`error-${index}`}
                  >
                    <span className={'font-semibold'}>
                      Line {errorData.index + 1}
                    </span>
                    <span>{errorData.message}</span>
                  </li>
                ))}
              </ul>
            )}
          </div>
        }
      >
        <p className="text-xs leading-relaxed text-gray-500 dark:text-gray-400">
          Paste or upload a CSV with one recipient per line and no header row:
          an address or ENS name, a comma, then the recipient&apos;s percent,
          for example <code>0x1234…abcd,12.5</code>. Ownership must add to 100.
        </p>
        <div className={'space-y-3'}>
          <div className={'space-y-2'}>
            <div className={'flex items-center space-x-4 text-xs'}>
              <label
                htmlFor={'file'}
                className={
                  'flex cursor-pointer items-center text-blue-500 transition hover:underline focus:outline-none'
                }
              >
                <ArrowUpTrayIcon className="mr-1 h-4 w-4" />
                Upload CSV
              </label>
              <input
                type={'file'}
                id={'file'}
                accept={'.csv'}
                onChange={(e) => handleFileUpload(e)}
                className={'hidden'}
              />
            </div>
            <Controller
              control={control}
              defaultValue={''}
              name={`bulkData`}
              render={({ field }) => (
                <textarea
                  placeholder={`splits.eth,2.5\n${ADDRESS_ZERO},0`}
                  disabled={isValidating}
                  className={
                    'h-48 w-full resize-none rounded border border-gray-300 bg-transparent px-3 py-2 font-mono text-sm leading-relaxed transition focus:border-blue-500 focus:shadow focus:outline-none dark:border-gray-600'
                  }
                  {...field}
                  ref={inputRef}
                />
              )}
              rules={{
                required: {
                  value: true,
                  message: 'Required',
                },
              }}
            />
          </div>
        </div>
      </SplitsDialogContent>
    </Dialog>
  )
}

export default BulkSetRecipients
