# Splits Explorer client

The Splits Explorer as a Next.js app you run on your own machine. It reads
protocol data from the GraphQL server in [`../server`](../server) and talks to
chains through your RPC endpoints and your wallet.

## Run it

Start the GraphQL server first (see its README). This app looks for it at
`http://localhost:8080/graphql`; if yours runs elsewhere, set
`NEXT_PUBLIC_GRAPHQL_URL` (see below).

From the repository root, with Node 22 and pnpm 10:

```sh
pnpm install
cp client/.env.example client/.env.local   # optional, see below
pnpm --filter @splits-explorer/client dev
```

Open http://localhost:3000.

For a production build: `pnpm --filter @splits-explorer/client build`, then
`pnpm --filter @splits-explorer/client start`.

## Settings

Every setting is optional. Put them in `client/.env.local` and restart the app
after changing one: Next.js reads them at startup.

| Variable | Default | |
|---|---|---|
| `NEXT_PUBLIC_GRAPHQL_URL` | `http://localhost:8080/graphql` | The GraphQL server |
| `NEXT_PUBLIC_ALCHEMY_API_KEY` | none | Alchemy serves Ethereum, Sepolia, Polygon, Optimism, Arbitrum, Base and Base Sepolia, and finds every token an account holds |
| `NEXT_PUBLIC_RPC_URL_<chainId>` | none | An RPC URL for one chain, for example `NEXT_PUBLIC_RPC_URL_1`. Takes precedence over Alchemy. |
| `NEXT_PUBLIC_WALLETCONNECT_PROJECT_ID` | none | Enables WalletConnect wallets. Without it you can still use a browser wallet, Coinbase Wallet or Safe. |

A chain with neither an Alchemy key nor its own RPC URL uses the public RPC
that viem lists for it, which is slow and rate limited.

Without an Alchemy key, balances only show for tokens on the app's built-in
token list, plus tokens an account has distributed before. Other ERC20s an
account holds won't appear. Set `NEXT_PUBLIC_ALCHEMY_API_KEY` to see all of
them.

Supported chain ids: 1 (Ethereum), 10 (Optimism), 56 (BSC), 100 (Gnosis),
137 (Polygon), 8453 (Base), 42161 (Arbitrum), 7777777 (Zora), and the testnets
11155111 (Sepolia) and 84532 (Base Sepolia). Turn on testnet mode in the
sidebar to see testnets.

## What it does

- Search by address or ENS name and view any Split, Waterfall, vesting module,
  liquid split, Swapper or pass-through wallet: recipients, balances, earnings
  and activity.
- With a wallet connected: the wallet's balances and activity on the home
  page, and the contract actions: distribute, withdraw (including from the
  Warehouse), vesting releases, waterfall and pass-through actions, editing
  and transferring control, and creating Splits, liquid Splits and Waterfalls.

The hosted Explorer had more. This copy leaves out sign-in, teams, saved
labels and the address book, watched wallets, statements, the admin pages,
featured accounts, link-preview images, and creating Swappers and Diversifiers
or swapping their balances. Swappers and Diversifiers still display, with
balances quoted by their oracle.

There is no token price feed, so the app shows token amounts and no USD
values. To add one, return prices from `fetchPrices` in
`src/utils/tokens.ts` and set `SHOW_USD_VALUES` in `src/utils/pricing.ts`.

## Checks

```sh
pnpm --filter @splits-explorer/client typecheck
pnpm --filter @splits-explorer/client eslint
pnpm --filter @splits-explorer/client prettier
```
