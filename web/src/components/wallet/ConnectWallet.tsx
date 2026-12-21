import React, { useState } from 'react'

import {
  ArrowTopRightOnSquareIcon,
  Square2StackIcon,
  WalletIcon,
} from '@heroicons/react/20/solid'
import { useConnectModal } from '@rainbow-me/rainbowkit'
import { useDisconnect } from 'wagmi'

import List from '~/components/List'
import SplitsAvatar from '~/components/SplitsAvatar'
import SplitsToggle from '~/components/SplitsToggle'
import CustomLogoutIcon from '~/components/custom-icons/CustomLogoutIcon'
import Button from '~/components/ui/button'
import {
  Dialog,
  DialogTrigger,
  SplitsDialogContent,
} from '~/components/ui/dialog'
import { CHAIN_INFO } from '~/constants/chains'
import { useAppDispatch, useAppSelector } from '~/hooks/redux'
import { selectTestnetMode, settingsActions } from '~/store/settingsSlice'
import {
  selectWeb3ConnectedAddress,
  selectWeb3ConnectedChain,
} from '~/store/splitsSlice'
import { isSupportedChainId } from '~/utils'
import {
  getExplorerAddressLinkChainId,
  shortenAddress,
} from '~/utils/addresses'
import { copyToClipboard } from '~/utils/copyToClipboard'

export default function ConnectWallet({
  fluid,
  preventDefault,
}: {
  fluid?: boolean
  preventDefault?: boolean
}): JSX.Element {
  const { openConnectModal } = useConnectModal()

  return (
    <Button
      type="button"
      fullWidth={fluid}
      onClick={(e) => {
        if (preventDefault) {
          e.preventDefault()
        }
        if (openConnectModal) {
          openConnectModal()
        }
      }}
    >
      <div>
        Connect<span className="hidden md:inline">&nbsp;Wallet</span>
      </div>
    </Button>
  )
}

export const ConnectWalletMobile = () => {
  const testnetMode = useAppSelector(selectTestnetMode)
  const appDispatch = useAppDispatch()
  const { openConnectModal } = useConnectModal()
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)
  const { disconnect } = useDisconnect()
  const connectedChain = useAppSelector(selectWeb3ConnectedChain)

  const [open, setOpen] = useState(false)

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger>
        {!connectedAddress && (
          <Button type="button" fullWidth size="sm">
            Connect
          </Button>
        )}
        {connectedAddress && (
          <SplitsAvatar address={connectedAddress} size={28} />
        )}
      </DialogTrigger>
      <SplitsDialogContent id="connect" title={'Connect'}>
        <>
          <List
            header="Settings"
            items={[
              {
                content: 'Testnet mode',
                className: 'cursor-auto',
                actionIcon: (
                  <SplitsToggle
                    isEnabled={testnetMode}
                    setValue={(enabled) =>
                      appDispatch(settingsActions.updateTestnetMode(enabled))
                    }
                  />
                ),
              },
            ]}
          />
          <List
            header="Wallet"
            footer={
              connectedAddress
                ? undefined
                : 'Sign and submit onchain transactions'
            }
            items={
              connectedAddress
                ? [
                    {
                      content: 'Copy address',
                      onClick: () =>
                        copyToClipboard(connectedAddress, 'Address copied!'),
                      meta: shortenAddress(connectedAddress),
                      image: <Square2StackIcon className="w-5" />,
                    },
                    ...(connectedChain && isSupportedChainId(connectedChain.id)
                      ? [
                          {
                            content: `Open ${
                              CHAIN_INFO[connectedChain.id].explorerName
                            }`,
                            image: (
                              <ArrowTopRightOnSquareIcon className="w-5" />
                            ),
                            href: {
                              path: getExplorerAddressLinkChainId(
                                connectedAddress,
                                connectedChain.id,
                              ) as string,
                              newTab: true,
                            },
                          },
                        ]
                      : []),
                    {
                      content: 'Disconnect',
                      image: <CustomLogoutIcon className="w-5" />,
                      onClick: () => disconnect(),
                    },
                  ]
                : [
                    {
                      content: 'Connect wallet',
                      image: <WalletIcon className="w-5" />,
                      onClick: openConnectModal,
                    },
                  ]
            }
          />
        </>
      </SplitsDialogContent>
    </Dialog>
  )
}
