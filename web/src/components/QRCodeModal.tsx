import React, { useRef } from 'react'

import { Dialog } from '@headlessui/react'
import { XMarkIcon } from '@heroicons/react/20/solid'
import QRCode from 'react-qr-code'

import Modal from '~/components/Modal'
import SplitsAvatar from '~/components/SplitsAvatar'
import { useDisplayName } from '~/hooks/useENS'
import { IAddress } from '~/types'

const QRCodeModal = ({
  id,
  setIsModalOpen,
}: {
  id: IAddress
  setIsModalOpen: (arg0: boolean) => void
}): JSX.Element => {
  const splitName = useDisplayName(id)

  const closeModal = () => {
    setIsModalOpen(false)
  }

  const cancelButtonRef = useRef(null)

  return (
    <Modal onClose={closeModal} initialFocus={cancelButtonRef}>
      <div className={'flex min-h-screen items-center justify-center'}>
        <Dialog.Overlay className={'fixed inset-0 z-40'} />
        <div
          className={
            'z-50 mx-2 w-full max-w-xs space-y-5 rounded-lg border border-gray-200 bg-white md:mx-auto md:p-5 dark:border-white/10 dark:bg-black dark:text-white'
          }
        >
          <Dialog.Title
            className={'flex items-center justify-between font-medium'}
          >
            <div className="flex items-center space-x-2">
              <SplitsAvatar address={id} size={22} />
              <div className="text-sm">{splitName}</div>
            </div>
            <button
              ref={cancelButtonRef}
              onClick={closeModal}
              className={
                'opacity-50 transition hover:opacity-100 focus:outline-none'
              }
            >
              <XMarkIcon className="h-5 w-5" />
            </button>
          </Dialog.Title>
          <div className="space-y-4">
            <div className="flex items-center justify-center rounded-xl bg-black p-2 dark:border dark:bg-[#000000]">
              <QRCode
                value={id}
                size={296}
                bgColor={'transparent'}
                fgColor={'#FFFFFF'}
                className={'rounded-md bg-black'}
              />
            </div>
            <div className="no-scrollbar w-full overflow-x-scroll text-center font-mono text-xs">
              {id}
            </div>
          </div>
        </div>
      </div>
    </Modal>
  )
}

export default QRCodeModal
