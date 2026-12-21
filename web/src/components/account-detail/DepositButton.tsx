import React, { useState } from 'react'

import { PaperAirplaneIcon } from '@heroicons/react/20/solid'

import DepositFundsModal from '~/components/DepositFundsModal'
import QRCodeModal from '~/components/QRCodeModal'
import { useAppSelector } from '~/hooks/redux'
import {
  selectIsChainMismatch,
  selectWeb3ConnectedAddress,
} from '~/store/splitsSlice'
import { IAddress } from '~/types'

const DepositButton = ({
  address,
  allowedTokens,
  defaultToken,
  type,
}: {
  address: IAddress
  allowedTokens?: string[]
  defaultToken?: string
  type: 'split' | 'vest' | 'waterfall' | 'swapper' | 'passThroughWallet'
}): JSX.Element => {
  const [isDepositFundsModalOpen, setIsDepositFundsModalOpen] =
    useState<boolean>(false)
  const [isQRCodeModalOpen, setIsQRCodeModalOpen] = useState<boolean>(false)

  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)
  const isChainMismatch = useAppSelector(selectIsChainMismatch)
  const isDisabled = isChainMismatch || !connectedAddress

  return (
    <>
      <div
        onClick={() => {
          if (!isDisabled) {
            setIsDepositFundsModalOpen(true)
          }
        }}
        className={`${!isDisabled && 'cursor-pointer'}`}
      >
        <PaperAirplaneIcon
          className={`w-4 text-gray-500 ${
            !isDisabled && 'hover:text-black dark:hover:text-white'
          } transition`}
        />
      </div>
      {isDepositFundsModalOpen && (
        <DepositFundsModal
          id={address}
          setIsFormOpen={setIsDepositFundsModalOpen}
          allowedTokens={allowedTokens}
          defaultToken={defaultToken}
          type={type}
        />
      )}
      {isQRCodeModalOpen && (
        <QRCodeModal id={address} setIsModalOpen={setIsQRCodeModalOpen} />
      )}
    </>
  )
}

export default DepositButton
