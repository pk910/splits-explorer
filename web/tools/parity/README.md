# Parity tool

Checks that this client answers the Explorer's GraphQL queries the way the
original Splits Explorer server does.

- The original server reads the Postgres dump Splits published.
- This client runs the same schema and resolvers on loaders that read the
  object store the dump was imported into (`src/gql`, `src/spx`).

The tool takes a sample of accounts from the dump, runs each of the client's
eight query documents on both sides and compares the JSON.

## Run it

```sh
# 1. The original server with the restored dump (docker; about 10 GB).
tools/parity/setup.sh up /path/to/splits-indexer.dump

# 2. Compare. The store defaults to https://splits-explorer.pk910.de/v1.
pnpm parity
pnpm parity --chains 1,100 --per-type 5
pnpm parity --store http://127.0.0.1:4173/v1     # with tools/serve.mjs --data <dir>

# 3. Remove the containers and the database volume.
tools/parity/setup.sh down
```

`setup.sh` builds the server from branch `main` of this repository. Postgres
listens on 127.0.0.1:55432, the server on 127.0.0.1:18080.

The run ends with `parity: PASS` (exit 0) if every difference belongs to one
of the classes below, otherwise with `parity: FAIL` and the first
unexplained differences. The full result is in `.work/parity/report.json`.

## The Splits SDK's requests

The SDK reads GraphQL data on its own in five places (a v1 split
distribution, the v1 "distribute and withdraw for all", a liquid split
distribution, waterfall metadata, swapper metadata). In the page those
requests are answered by `src/gql/local-fetch.ts`. `pnpm parity:sdk` runs the
SDK against the original server and against that wrapper and compares the
call data and metadata it returns, for a few contracts of each kind on
Ethereum. It reads token data on chain, through the public endpoint viem
lists unless `--rpc` names another, and never signs or sends anything.

## What is sampled

Per chain that is both in the store's manifest and known to the original
server: `--per-type` accounts of every account type (a fixed pseudo-random
pick, so two runs compare the same accounts), the two accounts with the most
events, the split with the most recipients, the two addresses that are
recipient of the most splits, the address with the most earnings rows, a
split that belongs to a liquid split, a diversifier, the zero address, and
an address without any activity.

For each account: `account`, the full account with related accounts, the
first 100 events, the split lookup, the account lookup over all chains, and
an activity feed of that account. Per chain: all sampled accounts in one
`accounts` request, and activity feeds over all of them, with and without
filters, first and second page. Once: the `snapshot` query.

The documents are read from `src/subgraph/*.ts`, so the tool always sends
what the client sends.

## Differences that are expected

| Class | Why |
|---|---|
| Events of one second in a different order | The original orders an account's events by time and then by Goldsky's row id (`_gs_gid`), which the store does not keep. The store orders by time, log index, id. |
| Page of events cut inside one second | Follows from the above: where a page ends in the middle of a second, the two sides keep different events of that second. |
| Related-accounts list cut at 1000 | The original returns an arbitrary 1000 rows of a longer list (no `ORDER BY`); the store returns the newest 1000. |
| `snapshot` | The original reports the last block in which any account changed, the store the block the chain is indexed through. The tool checks that the store is not behind. |
| Account referenced by id only | For `controller { id }` and the like the store answers the id without reading the account. The original answers null if the address has no `accounts` row. |

Not compared at all:

- The order of lists that have none in the original (balances, recipients,
  related accounts, the events derived from an event). They are compared as
  sets. Events, tranches and vesting streams are compared in order.
- `Split.recipientsUnknown` and `ChainSnapshot.frozen`, which the original
  schema does not have.
- Chains the original server does not serve (Holesky, Blast).
- `splits(filter:)`, `accounts(filter:)` and an activity feed without
  account filters. The store cannot answer them and the client never sends
  them.
- Event types the store does not hold as events of their own
  (`warehouseTransferEvent`, `warehouseReceivedTransferEvent`,
  `tokenWithdrawalEvent`). The original excludes the same three from every
  event query.
