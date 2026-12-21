import * as React from 'react'

import { toast } from 'sonner'

import Button, { ButtonProps } from '~/components/ui/button'
import ConnectWallet from '~/components/wallet/ConnectWallet'
import { CHAIN_INFO, SupportedChainId } from '~/constants/chains'
import { useAppSelector } from '~/hooks/redux'
import { useSwitchConnectedNetwork } from '~/hooks/utils'
import {
  selectWeb3ConnectedAddress,
  selectWeb3ConnectedChain,
} from '~/store/splitsSlice'

type TransactionButtonProps = ButtonProps & {
  chainId: SupportedChainId
}
const TransactionButton = React.forwardRef<
  HTMLButtonElement,
  TransactionButtonProps
>((props, ref) => {
  const { chainId, ...buttonProps } = props
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)
  const connectedChain = useAppSelector(selectWeb3ConnectedChain)

  const isChainMismatch = connectedChain?.id !== chainId

  const switchNetwork = useSwitchConnectedNetwork()

  if (!connectedAddress) {
    return <ConnectWallet fluid={buttonProps.fullWidth} />
  }

  if (isChainMismatch) {
    return (
      <Button
        ref={ref}
        fullWidth={buttonProps.fullWidth}
        variant={buttonProps.variant}
        size={buttonProps.size}
        onClick={async (e) => {
          e.preventDefault()
          await switchNetwork(chainId, () => {
            toast.success(`Updated network to ${CHAIN_INFO[chainId].label}`)
          })
        }}
      >
        Update wallet network
      </Button>
    )
  }

  return <Button {...buttonProps}>{buttonProps.children}</Button>
})
TransactionButton.displayName = 'TransactionButton'
export default TransactionButton
