'use client'

import * as React from 'react'

import {
  ChevronLeftIcon,
  ExclamationTriangleIcon,
  ShieldCheckIcon,
} from '@heroicons/react/20/solid'
import { XMarkIcon } from '@heroicons/react/24/outline'
import * as DialogPrimitive from '@radix-ui/react-dialog'
import { useConnectModal } from '@rainbow-me/rainbowkit'
import { Drawer } from 'vaul'

import DropdownButton, { DropdownButtonItem } from '~/components/DropdownButton'
import Message from '~/components/Message'
import GasIcon from '~/components/custom-icons/CustomGasIcon'
import Button, { ButtonProps } from '~/components/ui/button'
import TransactionButton from '~/components/wallet/TransactionButton'
import { ADDRESS_ZERO } from '~/constants/addresses'
import { CHAIN_INFO, SupportedChainId } from '~/constants/chains'
import { useAppSelector } from '~/hooks/redux'
import useParseTokens from '~/hooks/useParseTokens'
import {
  selectWeb3ConnectedAddress,
  selectWeb3ConnectedChain,
} from '~/store/splitsSlice'
import { isSupportedChainId } from '~/utils'
import { isMobileDevice } from '~/utils/devices'
import { displayUsd } from '~/utils/pricing'
import { cn } from '~/utils/tailwind-utils'

const Dialog: React.FC<
  React.ComponentPropsWithoutRef<typeof DialogPrimitive.Root>
> = ({ ...props }) => {
  const isMobile = isMobileDevice()
  if (isMobile) {
    return <Drawer.Root {...props} />
  }
  return <DialogPrimitive.Root {...props} />
}
Dialog.displayName = DialogPrimitive.Root.displayName

const DialogTrigger = React.forwardRef<
  React.ElementRef<typeof DialogPrimitive.Trigger>,
  React.ComponentPropsWithoutRef<typeof DialogPrimitive.Trigger> & {
    className?: string
  }
>(({ className, ...props }, ref) => (
  <DialogPrimitive.Trigger
    ref={ref}
    className={cn('cursor-pointer outline-none', className)}
    {...props}
  />
))
DialogTrigger.displayName = DialogPrimitive.Trigger.displayName

const DialogPortal = DialogPrimitive.Portal

const DialogClose = DialogPrimitive.Close

const DialogOverlay = React.forwardRef<
  React.ElementRef<typeof DialogPrimitive.Overlay>,
  React.ComponentPropsWithoutRef<typeof DialogPrimitive.Overlay> & {
    className?: string
    asDiv?: boolean
  }
>(({ className, asDiv, ...props }, ref) => {
  const Component = asDiv ? 'div' : DialogPrimitive.Overlay
  return (
    <Component
      ref={ref}
      className={cn(
        'dark:backdrop-brightness-25 fixed inset-0 z-20 backdrop-brightness-50 data-[state=open]:animate-in data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=open]:fade-in-0',
        className,
      )}
      {...props}
    />
  )
})
DialogOverlay.displayName = DialogPrimitive.Overlay.displayName

const DialogContentBody = React.forwardRef<
  React.ElementRef<typeof DialogPrimitive.Content>,
  React.ComponentPropsWithoutRef<typeof DialogPrimitive.Content> & {
    onBack?: () => void
    className?: string
    id?: string
  }
>(({ children, onBack }, ref) => {
  const isMobile = isMobileDevice()

  return (
    <>
      {onBack && (
        <div className="absolute left-3 top-3 cursor-pointer rounded-lg p-0.5 text-gray-500 ring-offset-white hover:bg-gray-100 disabled:pointer-events-none data-[state=open]:bg-gray-100 dark:ring-offset-gray-950 dark:hover:bg-gray-900 dark:focus:ring-gray-500 dark:data-[state=open]:bg-gray-800">
          <ChevronLeftIcon
            className="h-5 w-5"
            strokeWidth={2}
            onClick={onBack}
          />
        </div>
      )}

      <div ref={ref} className="w-full">
        {children}
      </div>
      {isMobile ? (
        <Drawer.Close className="absolute right-3 top-3 rounded-full bg-gray-100 p-1 text-gray-500 ring-offset-white disabled:pointer-events-none data-[state=open]:bg-gray-100 dark:bg-gray-900 dark:ring-offset-gray-950 dark:focus:ring-gray-500 dark:data-[state=open]:bg-gray-800">
          <XMarkIcon className="h-4 w-4" strokeWidth={2} />
          <span className="sr-only">Close</span>
        </Drawer.Close>
      ) : (
        <DialogPrimitive.Close className="absolute right-3 top-3 rounded-lg p-0.5 text-gray-500 ring-offset-white hover:bg-gray-100 disabled:pointer-events-none data-[state=open]:bg-gray-100 dark:ring-offset-gray-950 dark:hover:bg-gray-900 dark:focus:ring-gray-500 dark:data-[state=open]:bg-gray-800">
          <XMarkIcon className="h-5 w-5" strokeWidth={2} />
          <span className="sr-only">Close</span>
        </DialogPrimitive.Close>
      )}
    </>
  )
})
DialogContentBody.displayName = 'DialogContentBody'

const DialogContent = React.forwardRef<
  React.ElementRef<typeof DialogPrimitive.Content>,
  React.ComponentPropsWithoutRef<typeof DialogPrimitive.Content> & {
    onBack?: () => void
    className?: string
    id?: string
    hideOverlay?: boolean
    largeWidth?: boolean
  }
>(({ id, className, hideOverlay, children, onBack, ...props }, ref) => {
  return (
    <DialogPortal>
      <DialogOverlay asDiv={hideOverlay} />
      <DialogPrimitive.Content
        ref={ref}
        className={cn(
          className,
          'overflow-hidden bg-white text-black dark:bg-black dark:text-white',
          'z-40 w-full rounded-none shadow-lg duration-200 focus-visible:outline-0 data-[state=open]:animate-in data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=open]:fade-in-0 data-[state=closed]:zoom-out-95 data-[state=open]:zoom-in-95 data-[state=closed]:slide-out-to-left-1/2 data-[state=closed]:slide-out-to-top-[48%] data-[state=open]:slide-in-from-left-1/2 data-[state=open]:slide-in-from-top-[48%] sm:rounded-2xl md:fixed md:left-[50%] md:top-[50%] md:grid md:translate-x-[-50%] md:translate-y-[-50%]',
          {
            'max-w-md': !props.largeWidth,
            'max-w-lg': props.largeWidth,
          },
        )}
        {...props}
      >
        <DialogContentBody id={id} onBack={onBack}>
          {children}
        </DialogContentBody>
      </DialogPrimitive.Content>
    </DialogPortal>
  )
})
DialogContent.displayName = DialogPrimitive.Content.displayName

const DrawerContent = React.forwardRef<
  React.ElementRef<typeof Drawer.Content>,
  React.ComponentPropsWithoutRef<typeof Drawer.Content> & {
    onBack?: () => void
    className?: string
    id?: string
  }
>(({ id, className, children, onBack, ...props }, ref) => {
  return (
    <Drawer.Portal>
      <Drawer.Overlay className="fixed inset-0 bg-black/40 backdrop-blur-sm backdrop-brightness-50 dark:backdrop-brightness-0" />
      <Drawer.Content
        ref={ref}
        className={cn(
          className,
          'border border-gray-200 bg-white text-black dark:border-gray-800 dark:bg-gray-900 dark:text-white',
          'fixed bottom-0 left-0 right-0 z-40 mt-24 flex flex-col rounded-t-[10px]',
        )}
        {...props}
      >
        <DialogContentBody id={id} onBack={onBack}>
          {children}
        </DialogContentBody>
      </Drawer.Content>
    </Drawer.Portal>
  )
})
DrawerContent.displayName = DialogPrimitive.Content.displayName

const DialogHeader = ({
  className,
  ...props
}: React.HTMLAttributes<HTMLDivElement> & {
  className?: string
}) => (
  <div
    className={cn('flex flex-col text-center sm:text-left', className)}
    {...props}
  />
)
DialogHeader.displayName = 'DialogHeader'

const DialogTitle = React.forwardRef<
  React.ElementRef<typeof DialogPrimitive.Title>,
  React.ComponentPropsWithoutRef<typeof DialogPrimitive.Title> & {
    className?: string
  }
>(({ className, ...props }, ref) => (
  <DialogPrimitive.Title
    ref={ref}
    className={cn(
      'w-full max-w-xs text-pretty p-4 text-center text-base font-medium leading-none',
      className,
    )}
    {...props}
  />
))
DialogTitle.displayName = DialogPrimitive.Title.displayName

const DialogBody = React.forwardRef<
  React.ElementRef<typeof DialogPrimitive.Description>,
  React.ComponentPropsWithoutRef<typeof DialogPrimitive.Description> & {
    className?: string
  }
>(({ className, ...props }, ref) => (
  <div ref={ref} className={cn('text-sm', className)} {...props} />
))
DialogBody.displayName = 'DialogBody'

interface IDialogContentButtonProps extends ButtonProps {
  text?: string
}

type IDeleteButtonProps = IDialogContentButtonProps

type IAppButtonProps = IDialogContentButtonProps

type ICancelButtonProps = IDialogContentButtonProps

type ITransactionButtonProps = IDialogContentButtonProps & {
  gasEstimate?: bigint
  chainId: SupportedChainId
}

type IDropdownButtonProps = IDialogContentButtonProps & {
  items: DropdownButtonItem[]
}

interface ISplitsDialogContentProps {
  id: string
  title: string | React.ReactNode
  children?: React.ReactNode[] | React.ReactNode | string
  footer?: string | React.ReactNode
  onBack?: () => void
  onClose?: () => void
  deleteButton?: IDeleteButtonProps
  appButton?: IAppButtonProps
  cancelButton?: ICancelButtonProps
  dropdownButton?: IDropdownButtonProps
  transactionButton?: ITransactionButtonProps
  hideOverlay?: boolean
  actionSection?: React.ReactNode
  largeWidth?: boolean
}

function renderButton(buttonProps: IDialogContentButtonProps) {
  const { onClick } = buttonProps

  if (onClick) {
    return <Button {...buttonProps}>{buttonProps.text}</Button>
  }
  return (
    <DialogClose asChild>
      <Button {...buttonProps}>{buttonProps.text}</Button>
    </DialogClose>
  )
}

const SplitsDialogContentActions = ({
  footer,
  deleteButton,
  appButton,
  cancelButton,
  dropdownButton,
  actionSection,
}: {
  footer?: string | React.ReactNode
  deleteButton?: IDeleteButtonProps
  appButton?: IAppButtonProps
  cancelButton?: ICancelButtonProps
  dropdownButton?: IDropdownButtonProps
  actionSection?: React.ReactNode
}) => {
  const appAndCancelButtons = (
    <div className="z-10 flex justify-between space-x-4 justify-self-end">
      {cancelButton &&
        renderButton({
          fullWidth: false,
          ...cancelButton,
          text: cancelButton.text || 'Cancel',
          variant: 'tertiary',
        })}
      {appButton &&
        renderButton({
          ...appButton,
          className: 'justify-self-end',
        })}
      {dropdownButton && <DropdownButton {...dropdownButton} />}
    </div>
  )

  const buttons = deleteButton ? (
    <div className="z-10 flex items-center justify-between gap-1">
      {deleteButton &&
        renderButton({
          ...deleteButton,
          variant: 'danger',
        })}
      {appAndCancelButtons}
    </div>
  ) : (
    appAndCancelButtons
  )

  return (
    <div className="sticky bottom-0 flex flex-col space-y-3 px-6 pb-6 pt-3">
      <div className="relative z-10">{footer}</div>
      {actionSection ?? buttons}
    </div>
  )
}

const SplitsDialogContentTransactionAction = ({
  transactionButton,
}: {
  transactionButton: ITransactionButtonProps
}) => {
  const { gasEstimate, chainId, ...rest } = transactionButton

  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)
  const { parseTokenToCurrency } = useParseTokens()
  const connectedChain = useAppSelector(selectWeb3ConnectedChain)
  const { openConnectModal } = useConnectModal()

  const isChainMismatch = connectedChain?.id !== chainId

  return (
    <div className="space-y-3 px-6 pb-6 pt-3">
      {connectedAddress ? (
        isChainMismatch ? (
          <Message
            text={`You're connected to ${
              connectedChain?.id && isSupportedChainId(connectedChain.id)
                ? CHAIN_INFO[connectedChain.id as SupportedChainId].label
                : connectedChain?.name
            }`}
            icon={<ExclamationTriangleIcon />}
            className="font-medium"
            variant="warning"
          />
        ) : (
          <Message
            text="This transaction will need wallet approval"
            icon={<ShieldCheckIcon />}
            className="font-medium"
            meta={
              gasEstimate ? (
                <div className="flex items-center space-x-1.5">
                  <GasIcon className="self-center" />
                  <div>
                    {displayUsd(
                      parseTokenToCurrency(ADDRESS_ZERO, gasEstimate, chainId),
                    )}
                  </div>
                </div>
              ) : undefined
            }
          />
        )
      ) : (
        <Message
          text="You must connect a wallet to submit this transaction."
          variant="warning"
          icon={<ExclamationTriangleIcon />}
        />
      )}

      {gasEstimate}

      {connectedAddress ? (
        <TransactionButton
          fullWidth
          chainId={chainId}
          {...rest}
          variant="default"
        >
          {transactionButton.text}
        </TransactionButton>
      ) : (
        // TODO: handle rainbowkit dialog-on-dialog issue
        <DialogClose asChild>
          <Button onClick={openConnectModal} fullWidth>
            <div>
              Connect<span className="hidden md:inline">&nbsp;Wallet</span>
            </div>
          </Button>
        </DialogClose>
      )}
    </div>
  )
}

const SplitsDialogContent = ({
  id,
  title,
  children,
  footer,
  appButton,
  deleteButton,
  cancelButton,
  dropdownButton,
  transactionButton,
  onBack,
  hideOverlay,
  actionSection,
  largeWidth,
}: ISplitsDialogContentProps) => {
  const isMobile = isMobileDevice()
  const content = (
    <>
      <DialogHeader>
        <div className="flex justify-center">
          <DialogTitle>{title}</DialogTitle>
        </div>
      </DialogHeader>
      <DialogBody>
        <div className="max-h-[540px] w-full space-y-6 break-words px-6 pb-6 pt-3 md:overflow-y-auto">
          {children}
        </div>
        {(actionSection ||
          deleteButton ||
          appButton ||
          cancelButton ||
          dropdownButton) && (
          <SplitsDialogContentActions
            footer={footer}
            deleteButton={deleteButton}
            appButton={appButton}
            cancelButton={cancelButton}
            dropdownButton={dropdownButton}
            actionSection={actionSection}
          />
        )}

        {transactionButton && (
          <SplitsDialogContentTransactionAction
            transactionButton={transactionButton}
          />
        )}
      </DialogBody>
    </>
  )

  if (isMobile) {
    return (
      <DrawerContent id={id} onBack={onBack}>
        {content}
      </DrawerContent>
    )
  }
  return (
    <DialogContent
      hideOverlay={hideOverlay}
      id={id}
      onBack={onBack}
      largeWidth={largeWidth}
    >
      {content}
    </DialogContent>
  )
}

export { Dialog, DialogTrigger, SplitsDialogContent }
