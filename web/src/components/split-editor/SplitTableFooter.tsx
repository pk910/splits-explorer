import React, { useState } from 'react'

import { round } from 'lodash'
import { AlertCircle, Check } from 'lucide-react'

import ProgressIndicator from '~/components/ProgressIndicator'
import Tooltip from '~/components/Tooltip'
import BulkSetRecipients from '~/components/split-editor/BulkSetRecipients'
import Button from '~/components/ui/button'
import { SPLIT_RECIPIENT_MAX_DECIMALS } from '~/constants/splits'
import { SplitForm } from '~/hooks/useSplitAction'
import { IAddress, IRecipient } from '~/types'
import { getAddress } from '~/utils/addresses'

export const SplitTableFooter = ({
  totalAllocated,
  decimalScale,
  recipients,

  onReplaceRecipients,
}: {
  totalAllocated: number
  menuOptions: {
    title: string
    onClick: () => void
  }[]
  decimalScale: number
  recipients: IRecipient[] | SplitForm['recipients']
  onReplaceRecipients: (newRecipients: IRecipient[]) => void
}): JSX.Element => {
  const [isBulkUploadFlowOpen, setIsBulkUploadFlowOpen] = useState(false)

  return (
    <div className="SplitTableFooter space-y-2">
      <div className="hidden items-center space-x-2 px-3 text-xs md:flex">
        <Tooltip
          content={`${round(
            100 - totalAllocated,
            SPLIT_RECIPIENT_MAX_DECIMALS,
          )}% remaining`}
          delay={0}
        >
          <div className="flex items-center justify-end space-x-2">
            <div className="relative hidden md:flex">
              {round(totalAllocated, SPLIT_RECIPIENT_MAX_DECIMALS) ===
                100.0 && (
                <div className="absolute inset-x-0 inset-y-0 flex items-center justify-center">
                  <Check
                    strokeWidth={3}
                    className="h-3 w-3 text-white dark:text-black"
                  />
                </div>
              )}
              {round(totalAllocated, SPLIT_RECIPIENT_MAX_DECIMALS) > 100.0 && (
                <div className="absolute inset-x-0 inset-y-0 flex items-center justify-center">
                  <AlertCircle className="h-3 w-3 text-white dark:text-black" />
                </div>
              )}
              <ProgressIndicator
                size={18}
                percentFilled={totalAllocated}
                color={
                  round(totalAllocated, SPLIT_RECIPIENT_MAX_DECIMALS) > 100.0
                    ? `text-red-500`
                    : round(totalAllocated, SPLIT_RECIPIENT_MAX_DECIMALS) ==
                        100.0
                      ? `text-green-500`
                      : round(totalAllocated, SPLIT_RECIPIENT_MAX_DECIMALS) > 0
                        ? `text-blue-500`
                        : undefined
                }
              />
            </div>
            <div className="flex items-center text-xs">
              {round(totalAllocated, SPLIT_RECIPIENT_MAX_DECIMALS)}%
            </div>
          </div>
        </Tooltip>
        <span>
          {round(totalAllocated, SPLIT_RECIPIENT_MAX_DECIMALS) !== 100.0 &&
            'Total allocated must equal 100%'}
        </span>
        <Button
          variant="secondaryAction"
          onClick={() => setIsBulkUploadFlowOpen(true)}
          size="xs"
          type="button"
        >
          Upload CSV
        </Button>
      </div>
      {isBulkUploadFlowOpen && (
        <BulkSetRecipients
          setIsModalOpen={setIsBulkUploadFlowOpen}
          recipients={recipients.map((recipient) => {
            let formattedAddress: IAddress = '0x'
            try {
              formattedAddress = getAddress(recipient.address)
            } catch {
              // Recipients may get temporarily reset when assigning the bulk recipients values.
              // That means the address won't be valid for a render
            }

            return {
              ...recipient,
              address: formattedAddress,
              ownership:
                recipient.ownership !== undefined ? recipient.ownership : 0,
            }
          })}
          decimalScale={decimalScale}
          onReplaceRecipients={onReplaceRecipients}
        />
      )}
    </div>
  )
}
