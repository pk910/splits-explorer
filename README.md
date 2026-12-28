# Splits Explorer, self-hosted

A fork of the [Splits Explorer](https://github.com/0xSplits/explorer) that runs
without the original backend. The web client is the original one with its data
layer replaced; the data comes from an indexer in this repository instead of a
hosted server and database.

This is an unofficial copy. It is not operated by Splits.

## How it works

```
 chains (JSON-RPC, eth_getLogs)
        │
  splits-indexer ──writes──▶ object store (S3 bucket or a directory)
                                   │  files under v1/
                             web server / CDN
                                   │
                              web client (static site, reads the files)
```

- **`indexer/`** is a Go module with two programs:
  - `splits-import` fills an empty store once from a Postgres dump of the
    original Splits database.
  - `splits-indexer` then follows the chains and keeps the store current.
- **The store** is a set of small files, one head per address plus numbered
  files for long lists. A page reads only the files of the address it shows.
  [`docs/format.md`](docs/format.md) describes every file; the schema is
  [`proto/splits/v1/files.proto`](proto/splits/v1/files.proto).
- **`web/`** is the client, built as a static site. It reads the store over
  HTTP under `/v1/` and talks to RPC endpoints and the visitor's wallet for
  live balances and transactions. See [`web/README.md`](web/README.md).
- **`deploy/`** has example configurations, a container image for the indexer,
  a systemd unit and an Apache configuration.

There is no database and no API server. Anything that can serve files can serve
the store.

## Requirements

| For | Needs |
|---|---|
| indexer and importer | Go 1.27 |
| importing the dump | PostgreSQL client tools (`pg_restore`), about 5 GB of free disk for work files |
| web client | Node 22, pnpm 10 |
| changing the schema | `protoc` with `protoc-gen-go` (indexer) and `protoc-gen-es` (web) |
| a store | an S3-compatible bucket, or a local directory for development |
| following chains | a JSON-RPC endpoint per chain that serves `eth_getLogs` |

## 1. Build

```sh
cd indexer
go build -o bin/splits-import  ./cmd/splits-import
go build -o bin/splits-indexer ./cmd/splits-indexer
```

`make build`, `make test` and `make lint` do the same with the project's
settings.

## 2. Configure the store

Both programs take a YAML file. The store section is the same in both and must
point at the same place.

A local directory, for development:

```yaml
store:
  type: fs
  path: /srv/splits/store
```

An S3-compatible bucket:

```yaml
store:
  type: s3
  envFile: /etc/splits-indexer/s3.env   # S3_ENDPOINT, S3_REGION, S3_BUCKET, S3_ACCESS_KEY, S3_SECRET_KEY
  prefix: ""
  pathStyle: true
  writesPerSecond: 200
```

Keys and endpoint URLs live in the env files, never in the YAML. Complete
examples: [`deploy/import/config.example.yaml`](deploy/import/config.example.yaml)
and [`deploy/indexer/config.example.yaml`](deploy/indexer/config.example.yaml).

Files a browser reads are written with the `public-read` grant; the indexer's
own state under `v1/{chain}/x/` is not.

## 3. Import the dump

The import needs an empty store and a dump of the original database in
`pg_dump` custom format. It reads the dump as a stream:

```sh
pg_restore -a -f - splits-indexer.dump \
  | bin/splits-import import --config import.yaml --report import-report
```

- `import.workDir` in the configuration is where the importer keeps its work
  files while it runs. Put it on a real disk with a few GB free, not on a
  RAM-backed `/tmp`.
- Into a local directory the import takes a few minutes. Into a bucket it is
  limited by the write rate: about 1.3 million files.
- A file that would exceed the size its kind allows stops the import with the
  file's key and size.
- `import-report.txt` lists, per kind of file, how many were written and the
  largest ones.

To check the result against the dump:

```sh
pg_restore -a -f - splits-indexer.dump \
  | bin/splits-import verify dump --config import.yaml
```

It compares accounts, contract settings, members and shares, token totals and
the number of events per address and kind, and prints PASS or FAIL per chain.

## 4. Run the indexer

The indexer continues from where the import stopped. Its configuration adds a
cache directory, the RPC endpoints and the chains to follow:

```yaml
store: { ... }                       # as for the import
cacheDir: /var/lib/splits-indexer/cache
rpcEnvFile: /etc/splits-indexer/rpc.env   # RPC_MAINNET=..., RPC_BASE=..., one line per chain, see below
chains:
  mainnet: { requestsPerSecond: 2 }
  base:    { requestsPerSecond: 2, pollInterval: 5m }   # this chain is asked less often
  # optimism, arbitrum-one, matic, zora, bsc, xdai, sepolia, base-sepolia, hoodi
pollInterval: 60s                    # pause of a chain at the head before it asks for new blocks
```

```sh
bin/splits-indexer run --config indexer.yaml
```

- It indexes finalized blocks only and writes each batch as whole files, so a
  crash or restart loses nothing.
- `SIGTERM` finishes the commit in progress and exits.
- A chain the store has no files of is indexed from the first block of its
  contracts. `hoodi` is not in the dump and starts this way; it needs no import.
- A chain whose endpoints fail keeps retrying on its own, with a pause of up to
  five minutes; the other chains go on. An endpoint that answers that its quota
  is used up or that it does not serve the chain is left alone for 15 minutes.
- `pollInterval` is the pause between two rounds of a chain that has reached
  the finalized block; a chain that is behind does not pause. It may be set per
  chain, for example a minute on an own node and longer on a plan with a daily
  quota.
- A chain may have several endpoints, with priorities and weights. A line of the
  env file lists priority groups separated by `;`, the endpoints of a group
  separated by `,`, and an optional weight as `N*` in front of a URL:

  ```
  RPC_MAINNET=http://own-node:8545;2*https://one.example/key,https://two.example/key
  ```

  A request goes to the first group that has an endpoint available; within the
  group the requests go round by weight (here two of three to the first). An
  endpoint that failed, is rate limited or said that its quota is used up is
  not available for a while; the next group is used only while a whole group
  is unavailable. In the YAML file the same is
  `rpc: [{ url: ..., priority: 1, weight: 2 }, ...]`.
- The block range each endpoint accepts for log queries is learned per
  endpoint, and a log query goes only to endpoints that take its range and have
  its last block.
- Every `statsInterval` (an hour unless set, `0` switches it off) the log gets a
  line per endpoint that was used, a line per chain and a line about the
  process: memory, goroutines and the size of the cache.
- `--chain <name>` restricts a run to some chains; `--until-block <chain>=<n>`
  stops a chain at a block.

As a service: [`deploy/indexer/splits-indexer.service`](deploy/indexer/splits-indexer.service).
As a container, from the repository root:

```sh
docker build -f deploy/indexer/Dockerfile --build-arg VERSION=$(git rev-parse --short HEAD) -t splits-indexer .
docker run -v /etc/splits-indexer:/etc/splits-indexer -v splits-cache:/var/lib/splits-indexer splits-indexer
```

The image contains the indexer only, not the importer.

To look at what is stored:

```sh
bin/splits-indexer inspect --config indexer.yaml status
bin/splits-indexer inspect --config indexer.yaml mainnet <address>
bin/splits-indexer inspect --config indexer.yaml mainnet feed
```

### Token prices

With `prices.enabled: true` the indexer asks up to three public price services about the
tokens it knows on the mainnet chains and writes the prices it gets to
`v1/{chain}/prices`, so that browsers read them from the store. It uses no key. The
settings and their defaults are in `deploy/indexer/config.example.yaml`.

The services and what their pages state (read 2026-12-23); whether serving their
prices from your store fits their terms is yours to decide:

- DefiLlama, `coins.llama.fi`: "The free hosts (api.llama.fi, coins.llama.fi,
  stablecoins.llama.fi, yields.llama.fi) never read a key and are rate limited."
  The page names no terms, attribution or redistribution rule.
  <https://api-docs.defillama.com/>
- DexScreener, `api.dexscreener.com`: prices of pools of decentralized exchanges, thirty
  tokens per request. Its API terms
  <https://docs.dexscreener.com/api/api-terms-and-conditions> grant "a limited,
  non-exclusive, non-transferable, non-assignable, and revocable license", allow use
  "for both non-commercial and commercial purposes" and prohibit "making the API
  Services, or any portion thereof, available for third parties". They name no
  attribution. The reference <https://docs.dexscreener.com/api/reference> states
  "rate-limit 60 requests per minute" for some endpoints; the indexer stays at 30.
- CoinGecko, `api.coingecko.com`: without a key, "IP-based rate limiting — shared
  across all users on the same IP" <https://docs.coingecko.com/docs/common-errors-rate-limit>.
  Its API terms <https://www.coingecko.com/en/api_terms> ask for the message "Powered
  by Coingecko" shown prominently, say "We do not encourage caching or storage of
  Data" and "You should refresh the cache at least every 24 hours", and that "you are
  not permitted to sell, rent, lease, sub-license, re-distribute or syndicate access
  to the Coingecko API".

Each price in the file names its source. `prices.defiLlama`, `prices.dexScreener` and
`prices.coinGecko` switch the services; the last two are off unless you switch them
on. A token is asked about at DefiLlama first, then DexScreener, then CoinGecko.

### Icons

`deploy/apache/splits-explorer-icons.conf` serves token and network icons from the
site itself, under `/icons/`: a caching mirror of the Trust Wallet asset repository
(`assets-cdn.trustwallet.com`), so that a visitor's browser loads images from your
host and each image is fetched from there once. Include it after the rewrites file.

### Reports of held tokens

A token that reaches a contract by a plain transfer is in no event the indexer
follows. A visitor's browser that finds such a balance reports it, the indexer checks
the report on chain and lists the token for the contract (`docs/format.md`, sections 4a
and 11). Two parts, both optional:

1. The receiver, `deploy/api`, on the web server of the site (PHP 8.1 or later with
   `pdo_sqlite`, no other dependency). It queues the reports in an SQLite file, holds
   no credentials of the store and makes no outbound request.
   - The site's directory has the document root in `www/`; put the scripts of
     `deploy/api` into a sibling directory such as `api/`, never below `www/`.
     `deploy/apache/splits-explorer-api.conf` hands `/api/hint`, `/api/hints` and
     `/api/hints/ack` to `index.php`, answers the first only for requests that come
     through the CDN and the other two only for the indexer's address.
     `deploy/apache/splits-explorer-direct.conf` is an example for a host name that is
     served without the CDN: it sends visitors on to the main name and keeps the two
     paths of the indexer.
   - Copy `config.example.php` next to it as `config.php`, readable by the web server's
     user only, and set in it the path of the database, a token of at least 32
     characters and a salt. The script creates the database in the directory you name;
     that directory must exist, be writable by the web server's user and lie outside
     the document root. Until token and salt are set, every request is refused.
   - Behind a proxy or CDN, make `REMOTE_ADDR` the visitor's address (`mod_remoteip`):
     the pace of 20 reports per 10 minutes is counted per address.
   - The site posts reports to `/api/hint` and the indexer asks at `/api/hints`, so the
     scripts, the indexer and the site of one release go out together.
2. The indexer's loop, `hints.enabled: true` (settings in
   `deploy/indexer/config.example.yaml`): the address of the site, the same token as
   `HINTS_TOKEN` in the env file, and public RPC endpoints per mainnet chain. The checks
   never use the endpoints of `rpcEnvFile`.

Some chains have a contract that shows an account's native balance as the balance of a
token. Reports naming one are refused. If one was listed before the indexer knew the
address, `splits-indexer drop-alias-hints --config indexer.yaml` prints such listings
and, with `--apply`, takes them back; stop the indexer before applying.

## 5. Run the web client

```sh
cd web
pnpm install
cp .env.example .env.local    # every value is optional
```

Development, against a store in a local directory:

```sh
pnpm serve --data /srv/splits/store --port 4173 &   # serves the store's v1/ files
DEV_DATA_URL=http://localhost:4173/v1 pnpm dev      # the site on http://localhost:3000
```

or against any site that serves a store, by setting `DEV_DATA_URL` to its `/v1`.

Production is a static export:

```sh
pnpm build        # writes out/
```

Serve `out/` with any web server and make the store reachable on the same host
under `/v1/`, for example by proxying that path to the bucket.
[`deploy/apache/`](deploy/apache) has a configuration that does both, with the
rewrite rules the site's routes need and caching of the store's files by their
`Cache-Control` headers. It takes the export in the subdirectory `www/` of the
site's directory (copy `out/` there); what is not the export, such as the receiver
of reports below, lives beside `www/`, so that replacing the export touches nothing
else. `NEXT_PUBLIC_DATA_URL` changes where the site looks
for the store if it is not `/v1` on its own host.

RPC endpoints for the browser (`NEXT_PUBLIC_RPC_URL_<chain id>`) are built into
the site and visible to every visitor: use public endpoints there, never the
key of a paid provider.

## Repository layout

| Path | Content |
|---|---|
| `indexer/` | Go module: importer, indexer, the store's file format, the port of the protocol's accounting |
| `proto/splits/v1/` | schema of the store's files |
| `docs/format.md` | description of the storage format |
| `web/` | the web client |
| `deploy/` | example configurations, container image, systemd unit, Apache configuration |

## License

The web client is derived from 0xSplits/explorer and stays under its
Apache-2.0 license; see [`web/LICENSE`](web/LICENSE) and
[`web/NOTICE`](web/NOTICE).
