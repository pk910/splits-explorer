'use client'

import React, { useEffect, useState } from 'react'

import {
  DIVERSIFIER_CHAIN_IDS,
  ORACLE_CHAIN_IDS,
  SWAPPER_CHAIN_IDS,
} from '@0xsplits/splits-sdk/constants'
import { useRouter } from 'next/navigation'
import { mainnet, sepolia } from 'viem/chains'

import AccountType from '~/components/AccountType'
import Group from '~/components/Group'
import List from '~/components/List'
import Message from '~/components/Message'
import InputRow from '~/components/inputs/InputRow'
import NetworkSelectInput from '~/components/inputs/custom/NetworkSelectInput'
import OneColumnLayout from '~/components/page-layouts/OneColumnLayout'
import { CHAIN_INFO, SupportedChainId } from '~/constants/chains'
import { useAppSelector } from '~/hooks/redux'
import { selectTestnetMode } from '~/store/settingsSlice'
import { selectWeb3Chain } from '~/store/splitsSlice'
import { isTestnet } from '~/utils'
export default function NewContract(): JSX.Element {
  const chain = useAppSelector(selectWeb3Chain)
  const router = useRouter()
  const testnetMode = useAppSelector(selectTestnetMode)
  const defaultChain = testnetMode ? sepolia : mainnet

  const [selectedChainId, setSelectedChainId] = useState<SupportedChainId>(
    chain ? chain.id : defaultChain.id,
  )

  useEffect(() => {
    if (router) {
      router.push(`/new?chainId=${selectedChainId}`)
    }
  }, [router, selectedChainId])

  const supportsWaterfall = CHAIN_INFO[selectedChainId].supportsWaterfall
  const supportsLiquidSplits = CHAIN_INFO[selectedChainId].supportsLiquidSplits

  // Both need their factory and, for prices, the oracle of the network.
  const supportsSwapper = SWAPPER_CHAIN_IDS.includes(selectedChainId)
  const supportsDiversifier =
    DIVERSIFIER_CHAIN_IDS.includes(selectedChainId) &&
    ORACLE_CHAIN_IDS.includes(selectedChainId)

  const contracts = [
    {
      title: 'Split',
      description: 'Set the percent of future income each account receives',
      link: '/new/split',
      icon: <AccountType type="split" size={20} />,
      isEnabled: true,
    },
    {
      title: 'Swapper',
      description: 'Turn everything received into one token',
      link: '/new/swapper',
      icon: <AccountType type="swapper" size={20} />,
      isEnabled: supportsSwapper && ORACLE_CHAIN_IDS.includes(selectedChainId),
      disabledTooltip: 'Not available on this network',
    },
    {
      title: 'Waterfall',
      description: 'Set the order & amount each account gets paid',
      link: '/new/waterfall',
      icon: <AccountType type="waterfall" size={20} />,
      isEnabled: supportsWaterfall,
    },
    {
      title: 'Liquid Split',
      description: 'Let recipients transfer their shares in a Split using NFTs',
      link: '/new/split?type=liquid',
      icon: <AccountType type="liquidSplit" size={20} />,
      isEnabled: supportsLiquidSplits,
    },
    {
      title: 'Diversifier',
      description: 'Split income and swap each share into a token of choice',
      link: '/new/diversifier',
      icon: <AccountType type="passThroughWallet" size={20} />,
      isEnabled: supportsDiversifier,
      disabledTooltip: 'Not available on this network',
    },
  ]

  return (
    <OneColumnLayout narrow>
      <div className="space-y-12 rounded-3xl bg-white p-6 dark:bg-black">
        <div className="space-y-6">
          <div className="text-xl font-medium">New Contract</div>
          <div className="text-sm">
            Create a new smart contract that automatically routes onchain
            payments to different destinations. All contracts are audited and
            100% free to use.
          </div>
        </div>
        <div className="space-y-2">
          <Group>
            <InputRow
              label={'Network'}
              input={
                <NetworkSelectInput
                  selectedOption={selectedChainId}
                  emptyText="Select a network"
                  selectValue={(value) => {
                    setSelectedChainId(value as SupportedChainId)
                  }}
                />
              }
            />
          </Group>
          <div className="px-3 text-xs text-gray-500">
            This is the network on which your contract will be deployed
          </div>
        </div>
        {isTestnet(selectedChainId) && (
          <Message variant="info">
            <div>
              To view contracts created on testnets, turn on testnet mode in the
              sidebar.
            </div>
          </Message>
        )}
        <List
          footer="Select a contract to get started"
          items={contracts.map((c) => ({
            content: c.title,
            image: c.icon,
            isDisabled: !c.isEnabled,
            tooltip: !c.isEnabled
              ? 'disabledTooltip' in c
                ? c.disabledTooltip
                : 'Coming soon'
              : undefined,
            href: {
              path:
                c.link === '/new/split?type=liquid'
                  ? `${c.link}&chainId=${selectedChainId}`
                  : `${c.link}?chainId=${selectedChainId}`,
              newTab: false,
            },
          }))}
        />
      </div>
    </OneColumnLayout>
  )
}
