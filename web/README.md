# Splits Explorer, self-hosted web client

The Splits Explorer as a static site. It is the client of
[0xSplits/explorer](https://github.com/0xSplits/explorer) (Apache-2.0, see
[`NOTICE`](NOTICE)) with its data layer replaced: instead of asking a GraphQL
server, the page reads an object store that `splits-indexer` (the Go program
in this repository) keeps up to date, and runs the original
server's GraphQL schema and resolvers itself. Live balances and transactions
go from the browser to public RPC endpoints and the visitor's wallet.

This is an unofficial copy. It is not operated by Splits.

```
components ── the client's GraphQL documents, unchanged
                  │
            src/gql/execute.ts      schema and resolvers of the original server
                  │
            src/gql/resolvers/loaders   rewritten: rows from the store
                  │
            src/spx                 reader for the store format (docs/format.md)
                  │
            GET /v1/{chainId}/a/{address} ...
```

## Run it

With Node 22 and pnpm 10, in this directory:

```sh
pnpm install
pnpm dev          # http://localhost:3000, data from https://splits-explorer.pk910.de/v1
```

`pnpm dev` passes `/v1/` on to the store named by `DEV_DATA_URL`. To develop
against a store directory written by `splits-indexer` with the filesystem
store, serve it and point the dev server at it:

```sh
node tools/serve.mjs --data /path/to/store --port 4173 &
DEV_DATA_URL=http://127.0.0.1:4173/v1 pnpm dev
```

## Build and deploy

```sh
pnpm build        # writes the site to out/
node tools/serve.mjs   # serves out/ like production does, on http://127.0.0.1:4173
```

`out/` is plain files for any web server. Three things a static export cannot
do itself are the web server's job, and
[`deploy/apache/splits-explorer-rewrites.conf`](../deploy/apache/splits-explorer-rewrites.conf)
(in the repository root)
has them for Apache:

- Every `/accounts/<address>/` URL is answered with the one page that was
  built for the placeholder address `_` (`src/app/accounts/placeholder.ts`).
  The page reads the address from the URL.
- The redirects of old URLs (`/splits/<address>/` and others).
- Cache and robots headers.

The site expects the store under `/v1/` on its own host, so there is no CORS
setup anywhere.

## Settings

Every setting is optional. Put them in `.env.local`; Next.js builds
`NEXT_PUBLIC_` values into the site, so rebuild after changing one.

| Variable | Default | |
|---|---|---|
| `NEXT_PUBLIC_DATA_URL` | `/v1` | Where the store is read from |
| `DEV_DATA_URL` | `https://splits-explorer.pk910.de/v1` | `pnpm dev` only: the store `/v1/` is passed on to |
| `NEXT_PUBLIC_RPC_URL_<chainId>` | none | An RPC URL for one chain, for example `NEXT_PUBLIC_RPC_URL_1` |
| `NEXT_PUBLIC_WALLETCONNECT_PROJECT_ID` | none | Enables WalletConnect wallets. Without it you can still use a browser wallet, Coinbase Wallet or Safe. |

Each chain has a list of keyless public endpoints (`src/constants/rpc.ts`),
tried in order; an RPC URL set here is tried first. Public endpoints are
rate limited, so all reads are batched and folded into multicalls
(`src/utils/transport.ts`), and an endpoint that answers 429 is left alone
for a while. **There is no setting for a provider key, on
purpose:** anything built into the site is readable by every visitor. An RPC
URL you set here must be one you are willing to publish.

Balances of a contract are read on chain for the tokens on the app's built-in
token list, plus the tokens the indexed data knows for the account (its
balances and what it distributed before). Other ERC20s an account holds won't
appear.

Supported chain ids: 1 (Ethereum), 10 (Optimism), 56 (BSC), 100 (Gnosis),
137 (Polygon), 8453 (Base), 42161 (Arbitrum), 7777777 (Zora), and the testnets
11155111 (Sepolia) and 84532 (Base Sepolia). Turn on testnet mode in the
sidebar to see testnets.

## How fresh the data is

The indexer follows final blocks only. A confirmed transaction shows up here
once its block is final: after about a quarter of an hour on Ethereum, longer
on rollups. Account pages say through which block the chain is indexed.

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

USD values come from DefiLlama's public price API
(`https://coins.llama.fi/prices/current/...`, no key), asked from the browser
for all tokens of a page at once and kept for five minutes
(`src/utils/prices.ts`). A token without a confident price is shown by its
amount, never as $0.00, and a total says how many tokens it left out. While
the API cannot be reached, and on testnets, the app shows token amounts only.

## Checks

```sh
pnpm typecheck
pnpm eslint
pnpm prettier
pnpm test         # the store reader and the loaders, on node
pnpm parity       # against the original server, see tools/parity/README.md
pnpm check:wallet # the home page with a fake wallet connected: requests per host,
                  # 429s, whether the activity feed has events (serve out/ first)
pnpm proto        # regenerates src/spx/records from ../proto (needs protoc)
```
