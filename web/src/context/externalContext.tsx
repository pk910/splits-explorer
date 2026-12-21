'use client'

import React from 'react'

import {
  RainbowKitProvider,
  darkTheme,
  lightTheme,
  DisclaimerComponent,
  Theme,
  getDefaultConfig,
} from '@rainbow-me/rainbowkit'
import {
  phantomWallet,
  injectedWallet,
  metaMaskWallet,
  coinbaseWallet,
  rainbowWallet,
  walletConnectWallet,
  safeWallet,
} from '@rainbow-me/rainbowkit/wallets'
import { merge } from 'lodash'
import { Transport } from 'viem'
import { WagmiProvider } from 'wagmi'

import { SITE_URL, WALLETCONNECT_PROJECT_ID } from '~/config'
import { FULL_CHAIN_SUPPORT_LIST } from '~/constants/chains'
import { RPC_POLLING_RATE_MS } from '~/constants/splits'
import { sanitizeInjectedProviderAccounts } from '~/utils/sanitizeInjectedProviderAccounts'
import { MULTICALL_BATCH, chainTransport } from '~/utils/transport'

// These wallets connect through WalletConnect at least some of the time, and
// RainbowKit throws when it builds them without a project id.
const walletConnectWallets = WALLETCONNECT_PROJECT_ID
  ? [metaMaskWallet, walletConnectWallet, rainbowWallet, phantomWallet]
  : []

sanitizeInjectedProviderAccounts()

const config = getDefaultConfig({
  // Rainbow settings
  appName: 'Splits Explorer (local)',
  appDescription: 'View and manage Splits contracts',
  appUrl: SITE_URL,
  appIcon: `${SITE_URL}/favicon.ico`,
  wallets: [
    {
      groupName: 'Wallets',
      wallets: [
        injectedWallet,
        coinbaseWallet,
        ...walletConnectWallets,
        safeWallet,
      ],
    },
  ],
  projectId: WALLETCONNECT_PROJECT_ID,

  // Wagmi settings
  ssr: true, // TODO: cookie storage? https://wagmi.sh/react/guides/ssr
  chains: FULL_CHAIN_SUPPORT_LIST,
  transports: FULL_CHAIN_SUPPORT_LIST.reduce(
    (acc, chain) => {
      acc[chain.id] = chainTransport(chain.id)
      return acc
    },
    {} as { [chainId: number]: Transport },
  ),
  // Contract reads of wagmi's clients are folded into multicalls.
  batch: { multicall: MULTICALL_BATCH },
  pollingInterval: RPC_POLLING_RATE_MS,
})

export const WagmiProviderWrapper = ({
  children,
}: {
  children: JSX.Element
}) => {
  return <WagmiProvider config={config}>{children}</WagmiProvider>
}

const RainbowDisclaimer: DisclaimerComponent = ({
  Text,
  Link,
}: {
  Text: React.FunctionComponent<{
    children: React.ReactNode
  }>
  Link: React.FunctionComponent<{
    children: React.ReactNode
    href: string
  }>
}) => {
  return (
    <Text>
      <span>
        <span className="font-semibold">Using a Safe? </span> Open this app
        inside Safe{'{'}Wallet{'}'} as a custom app
        {WALLETCONNECT_PROJECT_ID ? (
          <>
            , or connect using{' '}
            <Link href="https://help.safe.global/en/articles/108235-how-to-connect-a-safe-to-a-dapp-using-walletconnect">
              WalletConnect
            </Link>
          </>
        ) : null}
        .
      </span>
    </Text>
  )
}

const customLightTheme = merge(
  lightTheme({
    borderRadius: 'small',
    fontStack: 'system',
  }),
  {
    fonts: {
      body: '-apple-system, BlinkMacSystemFont, Segoe UI, Roboto, Oxygen, Ubuntu, Cantarell, Fira Sans, Droid Sans, Helvetica Neue, sans-serif',
    },
  } as Theme,
)
const customDarkTheme = merge(
  darkTheme({
    borderRadius: 'small',
    fontStack: 'system',
  }),
  {
    fonts: {
      body: '-apple-system, BlinkMacSystemFont, Segoe UI, Roboto, Oxygen, Ubuntu, Cantarell, Fira Sans, Droid Sans, Helvetica Neue, sans-serif',
    },
  } as Theme,
)

export const RainbowProvider = ({ children }: { children: JSX.Element }) => {
  return (
    <RainbowKitProvider
      modalSize={'compact'}
      theme={{
        lightMode: customLightTheme,
        darkMode: customDarkTheme,
      }}
      appInfo={{
        appName: 'Splits Explorer (local)',
        disclaimer: RainbowDisclaimer,
      }}
    >
      {children}
    </RainbowKitProvider>
  )
}
