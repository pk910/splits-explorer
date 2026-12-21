import React from 'react'

import { Dialog } from '~/components/ui/dialog'
import { useWallet } from '~/context/walletContext'

const GlobalModal = (): JSX.Element => {
  const { globalModalState, setGlobalModalState } = useWallet()
  const { isOpen, content } = globalModalState

  return (
    <Dialog
      open={isOpen}
      onOpenChange={(open) => {
        // When the modal gets closed, we need to unmount the old content
        // to prevent it from lingering during subsequent openings
        const modalContent = open ? content : undefined

        setGlobalModalState({
          isOpen: open,
          content: modalContent,
        })
      }}
    >
      {content}
    </Dialog>
  )
}

export default GlobalModal
