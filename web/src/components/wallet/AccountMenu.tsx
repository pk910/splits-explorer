import React, { useState, useEffect } from 'react'

import { Listbox } from '@headlessui/react'
import { Square2StackIcon, CheckIcon } from '@heroicons/react/20/solid'
import { AlertTriangleIcon } from 'lucide-react'
import Image from 'next/image'
import { usePathname } from 'next/navigation'
import { toast } from 'sonner'

import ChainLogo from '~/components/ChainLogo'
import List from '~/components/List'
import SplitsAvatar from '~/components/SplitsAvatar'
import SplitsToggle from '~/components/SplitsToggle'
import Tooltip from '~/components/Tooltip'
import CustomLogoutIcon from '~/components/custom-icons/CustomLogoutIcon'
import {
  Dialog,
  DialogTrigger,
  SplitsDialogContent,
} from '~/components/ui/dialog'
import ConnectWallet from '~/components/wallet/ConnectWallet'
import {
  SupportedChainId,
  CHAIN_INFO,
  SUPPORTED_CHAINS,
} from '~/constants/chains'
import { useWallet } from '~/context/walletContext'
import { useAppDispatch, useAppSelector } from '~/hooks/redux'
import { useDisplayName } from '~/hooks/useENS'
import { useNavigation } from '~/hooks/useNavigation'
import { useSwitchConnectedNetwork } from '~/hooks/utils'
import { selectTestnetMode, settingsActions } from '~/store/settingsSlice'
import {
  selectWeb3ConnectedAddress,
  selectWeb3ConnectedChain,
} from '~/store/splitsSlice'
import { IAddress } from '~/types'
import {
  supportedNetworkNames,
  isSupportedChainId,
  isTestnet,
  getAllChainIds,
} from '~/utils'
import { shortenAddress } from '~/utils/addresses'
import { copyToClipboard } from '~/utils/copyToClipboard'

const TestnetModeToggle = (): JSX.Element => {
  const testnetMode = useAppSelector(selectTestnetMode)
  const appDispatch = useAppDispatch()

  return (
    <div className="flex items-center justify-between text-sm text-gray-500 dark:text-gray-400">
      <div>Testnet mode</div>
      <SplitsToggle
        isEnabled={testnetMode}
        setValue={(enabled) =>
          appDispatch(settingsActions.updateTestnetMode(enabled))
        }
      />
    </div>
  )
}

const AccountMenu = (): JSX.Element => {
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)
  return (
    <div className="flex flex-col space-y-4 px-2 py-1.5">
      <TestnetModeToggle />
      <div className="flex flex-shrink-0 items-end space-x-3 md:items-center md:space-x-4">
        {connectedAddress ? (
          <ConnectedAccountDisplay address={connectedAddress} />
        ) : (
          <ConnectWallet fluid />
        )}
      </div>
    </div>
  )
}

const ConnectedAccountDisplay = ({
  address,
}: {
  address: IAddress
}): JSX.Element => {
  const connectedChain = useAppSelector(selectWeb3ConnectedChain)

  const displayName = useDisplayName(address)

  const chainId = (connectedChain?.id ?? 1) as SupportedChainId
  const isSupported = isSupportedChainId(chainId)

  const [dialogOpen, setDialogOpen] = useState(false)
  const [isSwitchingNetwork, setIsSwitchingNetwork] = useState(false)

  const { disconnectWallet } = useWallet()
  const switchConnectedNetwork = useSwitchConnectedNetwork()

  const testnetMode = useAppSelector(selectTestnetMode)
  const availableChains = testnetMode
    ? SUPPORTED_CHAINS
    : SUPPORTED_CHAINS.filter((chain) => !isTestnet(chain.id))

  return (
    <Dialog
      open={dialogOpen}
      onOpenChange={(open) => {
        setDialogOpen(open)
        if (!open) {
          setIsSwitchingNetwork(false)
        }
      }}
    >
      <DialogTrigger asChild>
        <div className="group flex w-full cursor-pointer items-center justify-between">
          <div className="flex items-center space-x-3">
            <div className="relative flex flex-shrink-0">
              <SplitsAvatar
                address={address}
                size={24}
                className="transition group-hover:opacity-80"
              />
            </div>
            <div className="hidden group-hover:opacity-80 md:flex">
              {displayName}
            </div>
          </div>
          <div>
            <Tooltip
              content={
                !isSupported
                  ? `${connectedChain?.name} is not supported`
                  : `Connected to ${connectedChain?.name}`
              }
            >
              {isSupported ? (
                <ChainLogo chainId={chainId} />
              ) : (
                <AlertTriangleIcon size={20} className={'text-yellow-500'} />
              )}
            </Tooltip>
          </div>
        </div>
      </DialogTrigger>
      {isSwitchingNetwork ? (
        <SplitsDialogContent
          id="selectNetwork"
          title="Select Network"
          onBack={() => {
            setIsSwitchingNetwork(false)
          }}
        >
          <List
            items={availableChains.map((chain) => {
              return {
                content: <ChainLogo chainId={chain.id} withLabel />,
                onClick: async () => {
                  await switchConnectedNetwork(chain.id, () => {
                    setIsSwitchingNetwork(false)
                    setDialogOpen(false)
                    toast.success(`Connected to ${CHAIN_INFO[chain.id].label}`)
                  })
                },
              }
            })}
          />
        </SplitsDialogContent>
      ) : (
        <SplitsDialogContent
          id="accountMenu"
          title={
            <div className="flex items-center justify-center space-x-3">
              <SplitsAvatar
                address={address}
                size={24}
                className="transition group-hover:opacity-80"
              />
              <div>{displayName}</div>
            </div>
          }
        >
          <List
            items={[
              {
                content: 'Connected network',
                meta: isSupported ? (
                  <ChainLogo chainId={chainId} withLabel />
                ) : (
                  <AlertTriangleIcon size={20} className={'text-yellow-500'} />
                ),
                tooltip: 'Change network in your wallet',
                onClick: () => {
                  setIsSwitchingNetwork(true)
                },
              },
              {
                content: 'Copy address',
                onClick: () => copyToClipboard(address, 'Address copied!'),
                meta: shortenAddress(address),
                actionIcon: <Square2StackIcon className="w-4" />,
              },
              {
                content: 'Disconnect',
                onClick: disconnectWallet,
                actionIcon: <CustomLogoutIcon className="w-4" />,
              },
            ]}
          />
        </SplitsDialogContent>
      )}
    </Dialog>
  )
}

export const NetworkDropdown = ({
  currentChainId,
  listOpening = 'top',
}: {
  currentChainId: number
  listOpening?: 'top' | 'bottom'
}): JSX.Element => {
  const navigate = useNavigation()
  const pathname = usePathname()

  const switchConnectedNetwork = useSwitchConnectedNetwork()

  const connectedChain = useAppSelector(selectWeb3ConnectedChain)

  const [isViewingTestnets, setIsViewingTestnets] = useState(
    isTestnet(currentChainId),
  )

  const allChainIds = getAllChainIds(isViewingTestnets)

  const isOnTestnet = isTestnet(currentChainId)

  const [selectedNetworkId, setSelectedNetworkId] =
    useState<SupportedChainId | null>(
      isSupportedChainId(currentChainId) ? currentChainId : null,
    )

  useEffect(() => {
    if (
      currentChainId &&
      isSupportedChainId(currentChainId) &&
      currentChainId !== selectedNetworkId
    ) {
      setSelectedNetworkId(currentChainId)
      setIsViewingTestnets(isTestnet(currentChainId))
    } else if (
      selectedNetworkId !== null &&
      (!currentChainId || !isSupportedChainId(currentChainId))
    ) {
      setSelectedNetworkId(null)
      setIsViewingTestnets(false)
    }
  }, [currentChainId, selectedNetworkId])

  const switchNetwork = async (value: string) => {
    const newChainId = Number(value) as SupportedChainId
    if (!isNaN(newChainId)) {
      if (newChainId !== connectedChain?.id)
        await switchConnectedNetwork(newChainId)
      navigate(`${pathname}?chainId=${newChainId}`)
    }
  }

  return (
    <Listbox
      value={
        selectedNetworkId ? supportedNetworkNames[selectedNetworkId] : undefined
      }
      onChange={switchNetwork}
    >
      <div className={`relative flex-shrink-0`}>
        <Listbox.Button className={`group flex items-center rounded-full`}>
          {isOnTestnet && (
            <div className="mr-1 rounded-sm bg-red-100 px-1 text-sm font-medium text-red-600 dark:bg-red-800 dark:text-red-300">
              TESTNET
            </div>
          )}
          <Image
            src={CHAIN_INFO[selectedNetworkId ?? 1].logoUrl}
            alt={CHAIN_INFO[selectedNetworkId ?? 1].label}
            width={24}
            height={24}
            className="flex-shrink-0 rounded-full transition md:hover:opacity-80"
          />
        </Listbox.Button>
        <Listbox.Options
          className={`absolute z-40 mb-0.5 w-40 overflow-hidden rounded bg-black py-1 text-xs focus:outline-none md:shadow-lg dark:bg-[#000] ${
            listOpening === 'bottom' ? 'right-0 top-full mt-0.5' : 'bottom-full'
          }`}
        >
          <>
            <div className="flex items-center justify-between border-b border-white/30 px-3 py-1.5 pb-2.5">
              <div className="text-xs text-white">View Testnets</div>
              <SplitsToggle
                isEnabled={isViewingTestnets}
                setValue={setIsViewingTestnets}
              />
            </div>
            {allChainIds.map((chainId, idx) => (
              <Listbox.Option key={idx} value={chainId}>
                {({ active }) => {
                  const selected = selectedNetworkId === chainId
                  return (
                    <div
                      className={`flex w-full cursor-pointer items-center justify-between px-3 py-1.5 text-left text-white focus:outline-none ${
                        active && `bg-blue-500`
                      }`}
                    >
                      <div className="flex w-full items-center justify-between font-normal">
                        <div className={`flex w-full items-center space-x-2`}>
                          <Image
                            src={CHAIN_INFO[chainId].logoUrl}
                            alt={CHAIN_INFO[chainId].label}
                            width={20}
                            height={20}
                            className="rounded-full"
                          />
                          <div>{supportedNetworkNames[chainId]}</div>
                        </div>
                        {selected && <CheckIcon className={'h-4 w-4'} />}
                      </div>
                    </div>
                  )
                }}
              </Listbox.Option>
            ))}
          </>
        </Listbox.Options>
      </div>
    </Listbox>
  )
}

export default AccountMenu
