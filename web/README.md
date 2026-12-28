# Splits Explorer, self-hosted web client

The Splits Explorer as a static site. It is the client of
[0xSplits/explorer](https://github.com/0xSplits/explorer) (Apache-2.0, see
[`NOTICE`](NOTICE)) with its data layer replaced: instead of asking a
server, the page reads the files of an object store that `splits-indexer`
(the Go program in this repository) keeps up to date. Live balances and
transactions go from the browser to public RPC endpoints and the visitor's
wallet.

This is an unofficial copy. It is not operated by Splits.

```
components ── the app's own types (src/types)
                  │
            src/data/index.ts     accounts, lists, feeds, status
                  │
            src/data/account.ts, events.ts, relations.ts
                                  a file's records as the app's types
                  │
            src/data/file.ts      one file: 4-byte header, raw deflate,
                                  one message (docs/format.md)
                  │
            GET /v1/{chainId}/a/{address} ...
```

### How pages read the store

A page reads the files of the address it shows; `docs/format.md` describes
them.

- A page shows on first load what the original Explorer shows. It reads
  the account's file and, where that file does not hold everything, the
  files with all recipients or holders, with the totals in every token,
  with the newest roles in contracts (up to 1,000) and with the newest 100
  lines of activity. A swapper also reads the file of its oracle; a
  diversifier reads its split and that split's swappers; a recipient or
  tranche recipient that is a split is read for its own recipients.
- Older activity is read as the visitor scrolls.
- A line of activity is a summary. Opening it reads the file with its
  recipients, members or amounts; a line whose text sums over more tokens
  than the line holds reads that file at once. "Download CSV" reads every
  line and every such file when it is pressed.
- Explore reads the feed over all chains, which is the newest 50 lines and
  does not continue; with chains selected it reads those chains' feeds,
  which do. A contract type filter shows the matching lines among them.
- The home page with a wallet reads the wallet's file on each chain shown
  and merges the activity, newest first.
- Token symbols and decimals come from the table every file has of the
  tokens it mentions, then from the app's built-in list, then from the
  chain.
- "Indexed through block ..." comes from `v1/status`.
- The Splits SDK needs to know a contract's recipients or settings for a
  few transactions. Its data client gets them from the contract's files
  (`src/data/sdk.ts`); it never asks a server.

Decisions worth knowing:

- Activity kinds the app has no line for are not listed: changes of the
  distributor fee, pausing, ownership transfers of v2 contracts, swapper
  oracle and offer factor changes, wallet calls, and warehouse approvals
  and settings.
- A related contract is listed from the role the address has in it: its
  type, the share and the block the role began. Its fee and pause state
  are read with the contract when it is opened. Its balance is read from
  the chain for the ten tokens the address most recently had totals in.
- The list of an address's contracts shows each contract's total and last
  activity from the contract's own file, read for the rows on screen: the
  first ten before the visitor scrolls. The list is ordered by when the
  address got its role. A contract with totals in more than 50 tokens
  shows the total over its 50 most recently changed.
- A hover preview reads one file. It shows the number of recipients from
  it, and upstream contracts among the address's newest 25 roles.
- An account page does not look for the address on other chains.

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

[`deploy/web/deploy.sh`](../deploy/web/deploy.sh) builds the site and copies it
to a web server with rsync. It takes a settings file
([`deploy.example.env`](../deploy/web/deploy.example.env)) and refuses to copy
a build that came out without the WalletConnect project id.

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

| Variable                               | Default                               |                                                                                                        |
| -------------------------------------- | ------------------------------------- | ------------------------------------------------------------------------------------------------------ |
| `NEXT_PUBLIC_DATA_URL`                 | `/v1`                                 | Where the store is read from                                                                           |
| `DEV_DATA_URL`                         | `https://splits-explorer.pk910.de/v1` | `pnpm dev` only: the store `/v1/` is passed on to                                                      |
| `NEXT_PUBLIC_RPC_URL_<chainId>`        | none                                  | An RPC URL for one chain, for example `NEXT_PUBLIC_RPC_URL_1`                                          |
| `NEXT_PUBLIC_WALLETCONNECT_PROJECT_ID` | none                                  | Enables WalletConnect wallets. Without it you can still use a browser wallet, Coinbase Wallet or Safe. |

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
11155111 (Sepolia), 560048 (Hoodi) and 84532 (Base Sepolia). Hoodi has only
the warehouse and the v2 split factories, so only v2 splits exist there. Turn on testnet mode in the
sidebar to see testnets.

## How fresh the data is

The indexer follows final blocks only. A confirmed transaction shows up here
once its block is final: after about a quarter of an hour on Ethereum, longer
on rollups. Account pages say through which block the chain is indexed.

### The blocks after the stored data

The store follows the chain at a distance. With a wallet connected, a page
that lists activity (an account page, the home feed) asks a node for what
happened to its account after the store's newest block and shows it above
the stored lines: one request for the newest block and a few log queries,
when the page opens, after a transaction sent from the app, and once a
minute while the page is visible. The requests go through the wallet if it
is on the account's chain and through the chain's public endpoint
otherwise. One query covers at most 5,000 blocks, so a chain with fast
blocks needs two per kind of query when the page opens; a gap of more than
20,000 blocks is not read.

Only events a node can find by their contract or by the account in an
indexed field are read this way: withdrawals, control transfers and
distributor fees of a user; distributions, updates and control transfers of
a split; what a pass-through wallet passed on and its new pass-through
account; what a waterfall paid and what was recovered from it; new vesting
streams and releases, also for whom a vesting module pays; a swapper's
trades and its new beneficiary or token. Whatever else an address received
from a contract, liquid splits, a diversifier's swaps and new contracts
appear when the store has them. Without a wallet nothing is
asked and the pages show the stored data with its age.

## What it does

- Search by address or ENS name and view any Split, Waterfall, vesting module,
  liquid split, Swapper or pass-through wallet: recipients, balances, earnings
  and activity.
- With a wallet connected: the wallet's balances and activity on the home
  page, and the contract actions: distribute, withdraw (including from the
  Warehouse), vesting releases, waterfall and pass-through actions, editing
  and transferring control, and creating Splits, liquid Splits, Waterfalls,
  Swappers and Diversifiers.

The hosted Explorer had more. This copy leaves out sign-in, teams, saved
labels and the address book, watched wallets, statements, the admin pages,
featured accounts, link-preview images, and swapping the balances of
Swappers and Diversifiers. Their balances still display, quoted by their
oracle.

USD values come from the data store: the indexer publishes one price file
per chain that is not a testnet (`v1/{chain}/prices`), and the browser asks
no price service itself (`src/data/prices.ts`). A chain's file is read when
a page first shows a token of that chain and kept for five minutes; a price
older than six hours counts as none. A token without a price is never shown
as $0.00: a total says how many tokens it left out, and the balance list of
a contract shows them when its filter says so. On testnets the app shows
token amounts only.

## Checks

```sh
pnpm typecheck
pnpm eslint
pnpm prettier
pnpm test         # the file reader and the data layer, on node
pnpm check:requests # store requests and bytes per account page before any
                  # click (serve out/ first)
pnpm check:wallet # the home page with a fake wallet connected: requests per host,
                  # 429s, whether the activity feed has events (serve out/ first)
pnpm proto        # regenerates src/data/records from ../proto (needs protoc)
```
