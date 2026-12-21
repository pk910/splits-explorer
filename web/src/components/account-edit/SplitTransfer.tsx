import React from 'react'

import { useForm } from 'react-hook-form'
import { toast } from 'sonner'
import { isAddress } from 'viem'

import Group from '~/components/Group'
import Segment from '~/components/Segment'
import AddressInput from '~/components/inputs/AddressInput'
import Button from '~/components/ui/button'
import TransactionButton from '~/components/wallet/TransactionButton'
import { ADDRESS_ZERO } from '~/constants/addresses'
import { useAppSelector } from '~/hooks/redux'
import { hasENSDomain } from '~/hooks/useENS'
import {
  useTransferSplit,
  TransferSplitForm,
  useTransferSplitV2,
} from '~/hooks/useSplitAction'
import { selectAccount, selectWeb3ConnectedAddress } from '~/store/splitsSlice'
import { IAccount, IRecipient } from '~/types'
import { validateSplit } from '~/utils/account'
import { shortenAddress } from '~/utils/addresses'

export default function SplitTransfer({
  account,
}: {
  account: IAccount
}): JSX.Element {
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)
  const {
    transferSplit,
    makeSplitImmutable,
    isTransferring,
    isMakingImmutable,
  } = useTransferSplit()

  const {
    transferSplitV2,
    makeSplitImmutableV2,
    isTransferring: isTransferringV2,
    isMakingImmutable: isMakingImmutableV2,
  } = useTransferSplitV2()

  const existingSplit = validateSplit(
    useAppSelector((state) =>
      selectAccount(state, account.address, account.chainId),
    ),
  )
  if (!existingSplit)
    throw new Error(`Invalid address for split transfer: ${account.address}`)

  const canTransfer = connectedAddress === existingSplit.controller

  const { control, handleSubmit, watch, setValue, setError } =
    useForm<TransferSplitForm>({
      mode: 'onChange',
      defaultValues: {
        split: account.address,
        controller: existingSplit.controller,
      },
    })

  const controller = watch('controller')

  const validSplit =
    isAddress(controller) &&
    controller !== ADDRESS_ZERO &&
    controller !== existingSplit.controller

  const onSubmit = (data: TransferSplitForm) => {
    if (!canTransfer) {
      toast.error('Only the controller can initiate a transfer')
      return
    }
    if (existingSplit.type === 'split') transferSplit(data)
    else transferSplitV2(data)
  }

  return (
    <div className="space-y-8">
      <Segment
        title="Transfer Control"
        body={
          <div className={'space-y-4'}>
            <p className={'text-xs text-gray-500 dark:text-gray-400'}>
              You can transfer control of this Split to any wallet or smart
              contract that&apos;s able to submit transactions. The new
              Controller will need to accept the transfer in order to take
              control.
            </p>
            <form onSubmit={handleSubmit(onSubmit)} autoComplete={'off'}>
              <div className={'space-y-6'}>
                <Group label="Controller">
                  <AddressInput
                    control={control}
                    inputName="controller"
                    placeholder={shortenAddress(ADDRESS_ZERO)}
                    setValue={setValue}
                    setError={setError}
                    validationFunc={validateAddress([])}
                  />
                </Group>

                <TransactionButton
                  fullWidth
                  chainId={account.chainId}
                  isDisabled={!validSplit}
                  isLoading={isTransferring || isTransferringV2}
                  onClick={() => handleSubmit(onSubmit)}
                  type={'submit'}
                >
                  Transfer Control
                </TransactionButton>
              </div>
            </form>
          </div>
        }
      />
      <Segment
        title={'Remove Control'}
        body={
          <div className={'space-y-4'}>
            <p className={'text-xs text-gray-500 dark:text-gray-400'}>
              You can remove control to make this Split{' '}
              <span className="font-semibold">permanently immutable</span>. This
              Split will continue to operate in its current state, however,
              recipients will never change. This action is irreversible—be sure
              it&apos;s what you want.
            </p>
            <Button
              onClick={() => {
                if (!canTransfer) {
                  toast.error('Only the controller can make edits')
                  return
                }
                if (existingSplit.type === 'split')
                  makeSplitImmutable(account.address)
                else makeSplitImmutableV2(account.address)
              }}
              variant="danger"
              isLoading={isMakingImmutable || isMakingImmutableV2}
            >
              Remove Control
            </Button>
          </div>
        }
      />
    </div>
  )
}

const validateAddress =
  (otherRecipients: IRecipient[]) => (address: string) => {
    const lowerCaseAddress = address.toLowerCase()
    if (
      otherRecipients.some((r) => r.address.toLowerCase() === lowerCaseAddress)
    )
      return 'Address in use'
    else if (hasENSDomain(address)) return 'Searching for ENS...'
    return isAddress(address) || 'Invalid address'
  }
