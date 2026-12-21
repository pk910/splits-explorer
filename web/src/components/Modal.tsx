import React, { useEffect } from 'react'

import { Dialog } from '@headlessui/react'

import { useAppDispatch } from '~/hooks/redux'
import { pageActions } from '~/store/pageSlice'

const Modal = ({
  open = true,
  onClose,
  initialFocus,
  children,
}: {
  open?: boolean
  onClose: () => void
  initialFocus?: React.MutableRefObject<HTMLInputElement | null>
  children: JSX.Element
}): JSX.Element => {
  const dispatch = useAppDispatch()

  useEffect(() => {
    if (open) dispatch(pageActions.openModal())

    return () => {
      if (open) dispatch(pageActions.closeModal())
    }
  }, [open, dispatch])

  return (
    <Dialog
      open={open}
      onClose={onClose}
      className={
        'fixed inset-0 z-40 text-black backdrop-brightness-50 dark:text-white dark:backdrop-brightness-[15%]'
      }
      initialFocus={initialFocus}
    >
      {children}
    </Dialog>
  )
}

export default Modal
