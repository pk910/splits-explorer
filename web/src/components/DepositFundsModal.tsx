import React, { useRef } from 'react'

import { Dialog } from '@headlessui/react'
import { XMarkIcon } from '@heroicons/react/20/solid'
import { isEmpty } from 'lodash'
import { useForm, SubmitHandler } from 'react-hook-form'
import { usePromise } from 'react-use'
import { parseUnits } from 'viem'

import Modal from '~/components/Modal'
import SplitsAvatar from '~/components/SplitsAvatar'
import TokenSelector from '~/components/TokenSelector'
import TransactionButton from '~/components/wallet/TransactionButton'
import { ADDRESS_ZERO } from '~/constants/addresses'
import { useAppSelector } from '~/hooks/redux'
import { useDisplayName } from '~/hooks/useENS'
import { useDepositFunds } from '~/hooks/useSplitAction'
import { useTokenMetadata } from '~/hooks/useTokens'
import {
  selectWallet,
  selectWeb3Chain,
  selectWeb3ConnectedAddress,
} from '~/store/splitsSlice'
import { IAddress } from '~/types'
import { getAddress } from '~/utils/addresses'

type DepositFundsForm = {
  token: string
  amount: string
}

const DepositFundsModal = ({
  id,
  setIsFormOpen,
  title,
  allowedTokens,
  defaultToken,
  type,
}: {
  id: IAddress
  setIsFormOpen: (arg0: boolean) => void
  title?: string
  allowedTokens?: string[]
  defaultToken?: string
  type:
    | 'split'
    | 'vest'
    | 'waterfall'
    | 'swapper'
    | 'passThroughWallet'
    | 'splitV2'
    | 'splitV2o1'
    | 'splitV2o2'
}): JSX.Element => {
  const wallet = useAppSelector(selectWallet)
  const chain = useAppSelector(selectWeb3Chain)

  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)

  const depositFunds = useDepositFunds()
  const inputRef = useRef<HTMLInputElement | null>(null)

  const mounted = usePromise()
  const { register, setValue, watch, handleSubmit, reset } =
    useForm<DepositFundsForm>({
      defaultValues: { token: defaultToken ? defaultToken : ADDRESS_ZERO },
    })
  const { ref: amountRef, ...amountProps } = register('amount')
  const token = watch('token')
  const tokenMetadata = useTokenMetadata(token)
  const amountString = watch('amount')
  const displayAmount =
    !isEmpty(amountString) &&
    !isNaN(Number(amountString)) &&
    Number(amountString).toLocaleString(undefined, {
      maximumFractionDigits: 18,
    })
  const onSubmit: SubmitHandler<DepositFundsForm> = async ({
    token,
    amount,
  }) => {
    setIsFormOpen(false)
    await mounted(
      depositFunds(
        id,
        getAddress(token ?? ADDRESS_ZERO),
        tokenMetadata,
        parseUnits(amount, tokenMetadata?.decimals ?? 18),
        type,
      ),
    )
    reset()
  }

  const closeModal = () => {
    setIsFormOpen(false)
  }

  function TransferPreview({ from, to }: { from: IAddress; to: IAddress }) {
    return (
      <div className="grid grid-cols-2 gap-2 text-xs">
        <div className="space-y-1.5">
          <div>From</div>
          <div className="no-scrollbar flex w-full items-center space-x-2 overflow-x-scroll text-gray-500 dark:text-gray-400">
            <div className="flex flex-shrink-0">
              <SplitsAvatar address={from} size={16} />
            </div>
            <div className="whitespace-nowrap">
              {useDisplayName(from, chain?.id)}
            </div>
          </div>
        </div>
        <div className="space-y-1.5">
          <div>To</div>
          <div className="no-scrollbar flex w-full items-center space-x-2 overflow-x-scroll text-gray-500 dark:text-gray-400">
            <div className="flex flex-shrink-0">
              <SplitsAvatar address={to} size={18} />
            </div>
            <div className="whitespace-nowrap">
              {useDisplayName(to, chain?.id)}
            </div>
          </div>
        </div>
      </div>
    )
  }

  return (
    <Modal onClose={closeModal} initialFocus={inputRef}>
      <div className={'flex min-h-screen items-center justify-center'}>
        <Dialog.Overlay className={'fixed inset-0 z-40'} />
        <div
          className={
            'z-50 mx-2 w-full max-w-sm space-y-6 rounded-lg border border-gray-200 bg-white p-4 md:mx-auto md:p-5 dark:border-white/10 dark:bg-black'
          }
        >
          <Dialog.Title
            className={'flex items-center justify-between text-sm font-medium'}
          >
            <div>{title ?? 'Deposit Funds'}</div>
            <button
              onClick={closeModal}
              className={
                'opacity-50 transition hover:opacity-100 focus:outline-none'
              }
            >
              <XMarkIcon className="h-5 w-5" />
            </button>
          </Dialog.Title>
          {connectedAddress ? (
            <TransferPreview from={connectedAddress} to={id} />
          ) : (
            <div className="text-sm">Please connect your wallet.</div>
          )}
          <form onSubmit={handleSubmit(onSubmit)}>
            <div className={'grid w-full grid-cols-1 gap-5'}>
              {connectedAddress && wallet && (
                <TokenSelector
                  wallet={wallet}
                  allowedTokens={allowedTokens}
                  token={token}
                  setValue={setValue}
                />
              )}
              <div className="space-y-1.5">
                <div className="text-xs">Amount</div>
                <div className={'relative'}>
                  <input
                    placeholder={'0.0'}
                    type={'string'}
                    autoComplete={'off'}
                    autoFocus={true}
                    disabled={!connectedAddress}
                    {...amountProps}
                    ref={(e) => {
                      amountRef(e)
                      inputRef.current = e
                    }}
                    required
                    className={`w-full rounded border border-gray-200 px-3 py-2 text-sm focus:outline-none focus:ring-2 dark:border-gray-700 ${
                      connectedAddress ? `bg-transparent` : `bg-gray-100`
                    } overflow-hidden' transition`}
                  />
                </div>
              </div>

              <TransactionButton
                fullWidth
                chainId={chain!.id}
                isDisabled={!displayAmount}
                onClick={() => handleSubmit(onSubmit)}
                type={'submit'}
              >
                Deposit {displayAmount ? displayAmount + ' ' : ''}
                {tokenMetadata?.symbol}
              </TransactionButton>
            </div>
          </form>
        </div>
      </div>
    </Modal>
  )
}

export default DepositFundsModal
