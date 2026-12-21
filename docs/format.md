# The SPX store format, version 1

This is the format of the object store that `splits-indexer` writes and the Splits
Explorer reads. It is meant to be read by other programs too. Everything here is
stable within version 1: new record fields, new streams and new codecs may be added,
nothing is ever changed or reused.

The schema of the records is `proto/spx/v1/records.proto` (and `journal.proto` for
journals). This document describes what is around the records: the container, the
streams, how to fold them, and the keys.

## 1. Objects and keys

The store is a flat key space. Each chain has its own prefix.

```
v1/manifest                              JSON: format version, chains
v1/{chainId}/cursor                      JSON: last indexed block, last batch, time, frozen
v1/{chainId}/a/{address}                 account head            (address: 40 hex digits, lower case)
v1/{chainId}/a/{address}/e/{seq}         sealed event chunk      (seq: 6 digits, from 000000)
v1/{chainId}/a/{address}/r/{seq}         sealed relation chunk
v1/{chainId}/a/{address}/s/{gen}         large state object      (gen: 6 digits, from 000000)
v1/{chainId}/reg/contracts[/{seq}]       tracked contracts: address, type, created block
v1/{chainId}/reg/tokens[/{seq}]          tokens: address, symbol, decimals
v1/{chainId}/feed                        activity feed head: newest events of all contract accounts
v1/{chainId}/feed/{seq}                  sealed feed chunk       (seq: 6 digits, from 000000)
v1/{chainId}/j/{batch}                   journal of one batch    (batch: 10 digits)
```

A reader never lists the store. It derives every key from an address and from what the
head says.

- An address without any Splits activity has no head. Depending on the store that is
  a 404 or, for an anonymous request to OVHcloud Object Storage, a 403. Treat both as
  "empty account".
- A **head** is small and is rewritten when the account changes. Everything else under
  an account is written once and never changes, so it can be cached forever. An object
  served as immutable is never rewritten under the same key: if the content of sealed
  objects ever has to change, the store moves to a new version prefix (`v2/`).
- `manifest` and `cursor` are JSON, not SPX containers: they are the two objects an
  operator or a browser may want to read without a decoder.

```json
{"formatVersion":1,"chains":[{"id":1,"name":"mainnet","frozen":false}]}
{"block":26637819,"blockTime":1797369563,"batch":0,"time":"2026-12-21T17:25:00Z","frozen":false}
```

`blockTime` is the Unix time, in seconds, of the block the cursor stands at: the age of
the data. `time` is when the cursor was last written (the last commit). `batch` is 0 right after the import of the Splits dump; then `blockTime` is the time of the
chain's latest activity in the dump. `frozen` marks a chain that is
not indexed any further.

## 2. The container

Every other object is an SPX container: a 16-byte header followed by frames. All
integers are little endian.

```
file    := header frame*
header  := magic "SPX1"        4 bytes
           kind      u8        1 head, 2 sealed chunk or large state object, 3 journal, 4 registry head
           version   u8        format version: 1
           flags     u16       reserved, 0
           lastBatch u64       number of the last batch applied to this object
frame   := length    u32       number of bytes that follow in this frame (6 + payload)
           stream    u8        which logical stream the frame belongs to
           codec     u8        0 none, 1 raw deflate, 2 zstd (reserved, never written in version 1)
           crc       u32       CRC-32 (IEEE) of the payload as stored
           payload   bytes
```

After decompression a payload is a sequence of records. Each record is a Protocol
Buffers message prefixed by its length as an unsigned varint.

Rules for readers:

- Check the CRC of a frame before decoding it.
- Skip frames of streams you do not know. Skip fields you do not know (Protocol Buffers
  does that for you). An object written by a later version of the format is still an
  `SPX1` object.
- Codec 1 is raw deflate (RFC 1951) without a zlib or gzip wrapper. In a browser:
  `new DecompressionStream('deflate-raw')`.
- Frames can be concatenated. That is how the indexer adds to a head: it appends new
  frames and updates `lastBatch`, without decoding what is there.

Writers store payloads under 96 bytes uncompressed, and also larger ones that deflate
does not make smaller.

## 3. Streams

| Id | Stream | Record message | Found in |
|---|---|---|---|
| 0 | dir | `Directory` | heads |
| 1 | state | `StateRecord` | account heads, large state objects |
| 2 | rel | `Relation` | account heads, relation chunks |
| 3 | evt | `Event` | account heads, event chunks |
| 4 | contracts | `Contract` | contract registry (contract accounts, and oracles by `oracle`) |
| 5 | tokens | `Token` | token registry |
| 6 | journal | `JournalHeader`, `JournalMutation` | journals |
| 7 | feed | `FeedEntry` | feed heads, feed chunks |

### 3.1 dir

The last `Directory` record of a head wins. It says how much of the account lives
outside the head:

- per stream: the number of sealed chunks (numbered `000000` to count-1) and the number
  of records in them;
- `large_state`: if not zero, the state lives in the object `s/{large_state - 1}`.

A head without a `Directory` record has no sealed chunks and no large state object.

### 3.2 state

The state stream is folded by key; the last record per key wins and a `Delete` record
removes a key.

- The key of a record is its kind (which field of `StateRecord` is set): `account`,
  `split`, `waterfall`, `vesting`, `liquid_split`, `swapper`, `pass_through_wallet`,
  `univ3_oracle`, `chainlink_oracle`, `unknown_oracle`, `withdraw_config`,
  `basic_contract`.
- `token_amount` records are keyed by (kind, contract, token).
- `recipient_amount` records are keyed by (recipient, token).
- Order: the records of the large state object first (if the directory names one), then
  the state frames of the head in order.

A contract record carries its child rows: a `Split` its recipients, a `Waterfall` its
tranches, a `Vesting` its streams, a `LiquidSplit` its holders, and so on.

Token amounts are what the Splits subgraph kept per (account, token): `BALANCE` inside a
contract such as SplitMain or the warehouse, `EARNINGS`, `WITHDRAWN`, `DEPOSITED`, and
`DISTRIBUTED` (by the account itself, without contract). An amount can be negative, as
the subgraph had it: `negative` is set and `amount` is the absolute value.

#### Copies of other accounts' data

A page reads the objects of the address it shows and the chain's registries, and
nothing per related address. So an account carries copies of what its page lists
about others. The writer keeps every copy current in the batch that changes the
original, and `verify` checks that every copy equals its original.

In the state of a contract account:

- **Account types.** Next to every address a contract record names there is that
  address's account type: `Recipient.account_type`, `Holder.account_type`,
  `Tranche.recipient_type`, `Vesting.beneficiary_type`, `Split.controller_type`,
  `Split.pending_controller_type`, `Waterfall.non_waterfall_recipient_type`,
  `Swapper.owner_type`, `Swapper.beneficiary_type`, `PassThroughWallet.owner_type`,
  `PassThroughWallet.pass_through_account_type`. The type is unspecified for an
  address without an account record. When an address turns from a user into a
  contract, the records that name it are rewritten; that happens at most once per
  address. Nothing else about a named address is copied. In particular the number
  of recipients of a named split is not: a reader that needs it opens that split.
- **Recipient amounts.** In a split, one `RecipientAmount` per (recipient, token):
  what that address has earned from the split and withdrawn from it, copied from the
  address's own `EARNINGS` and `WITHDRAWN` token amounts whose contract is the split.
  A liquid split carries the same records for the split behind it. They are state
  records, so with many recipients they move into the large state object with the
  rest of the state. v2 push splits have none: the subgraph never recorded their
  recipients' earnings under the recipient's address.
- **A split's liquid split.** `Split.liquid_split` names the liquid split a split is
  the payout split of.
- **A liquid split's distributions.** `LiquidSplit.split_distributions`: what the
  split behind it has distributed, per token.

A swapper carries the address of its oracle and nothing about it: the oracle's type and
the token pairs it knows are in the oracle's own object (`v1/{chain}/a/{oracle}`).

`changed_block` on a contract record is the block in which the contract's own row last
changed; `since_block` on a recipient, holder or tranche is the block in which that
entry last changed. For a split, vesting module, liquid split, swapper and pass-through
wallet these move with the configuration only, and the relations of section 3.3 take
their `since_block` from them. A waterfall's row holds the total claimed and a tranche
the amount claimed from it, so there they move with every payout, and a waterfall's
relations do not carry them.

### 3.3 rel

Relations are the reverse index: the contracts in which this address has a role. They
are keyed by (role, contract, idx). A later record replaces an earlier one; a record with
`removed` set deletes the key.

Every relation follows from the contract's own records: the contract's page and the
related address's list say the same thing. A relation carries copies of the contract's
facts, so that a list of an address's contracts needs no other object:

| Field | Copy of |
|---|---|
| `contract_type`, `parent` | the contract's account type and parent kind |
| `paused` | whether a split, swapper or pass-through wallet is paused |
| `ownership`, `total_ownership` | for a recipient its allocation and the sum of the split's allocations; for a holder its holding and the sum of all holdings |
| `distributor_fee`, `direction` | a split's distributor fee and push or pull; a liquid split's distributor fee |
| `split` | for a holder: the split behind the liquid split |
| `since_block` | the block in which the entry (for recipients and holders) or the contract's settings (for controllers, owners, beneficiaries and pass-through accounts) last changed; 0 for the two roles of a waterfall, `TRANCHE_RECIPIENT` and `NON_WATERFALL_RECIPIENT` |

A relation carries only values that change with the contract's configuration. It says
nothing about the contract's activity: when the contract last did something is in the
contract's own account record.

The rule behind this, for every copy: a copy in another address's object is only
updated by an event that already writes to that object. An ordinary event of a contract
writes to the contract's object and to the objects of the addresses it files events
under, and nowhere else. Only rare changes of configuration rewrite objects they would
not otherwise touch: a contract's pause, fee, owner or controller, recipients, holders or
parent kind rewrite the relations of the related addresses; an address that turns from a user
into a contract rewrites the records that name it. A change of an oracle writes to the
oracle's object only.

Not copied: the contract's balances and distribution totals.

There is no relation from an oracle to the swappers that use it; a swapper names its
oracle in `Swapper.oracle`.

### 3.4 evt

Events are append-only, oldest first: sealed event chunks in order, then the evt frames
of the head. Within an account they are ordered by (timestamp, log index, id). To show
the newest activity first, read the head backwards and then the chunks from the highest
number down.

An event's original string id is

```
{id_prefix}-0x{tx_hash}-{log_index}{id_suffix}
```

for example `rec-de-0x…-12-0x…`; ids that do not have this shape are in `raw_id`.
`data` holds the key/value pairs the subgraph stored as a JSON object, in order;
`raw_data` holds that string verbatim where it is not a flat object of strings.

Events that derive from one another are stored together, so that no lookup across
accounts is needed:

- `upstream_event` is a copy of the event this one derives from;
- `children` are copies of the events that derive from this one.

Copies carry `account` (the address whose event it is) and have no `upstream_event` and
no `children` of their own. 

A derived event also says what a line about it needs without another account's object:

| Event | What it carries |
|---|---|
| any derived event | `upstream_account` and `upstream_account_type`: for a receive or distribute-distribution event that is the distributing split and which kind of split it is |
| `fromUserControlTransferEvent`, `toUserControlTransferEvent` | `counterparty`: the new controller on the event filed under the old one, and the reverse |
| `nftAddedEvent`, `nftRemovedEvent` | `counterparty`: the sender on an added event, the receiver on a removed one (absent for a mint or burn) |
| `receiveWaterfallFundsEvent` | the token in `data` |
| `receivePassThroughFundsEvent` | tokens and amounts in `upstream_event.balances` |
| `receiveOwnerSwappedDiversifierFundsEvent` | the swapped amount in `swap_balances`; the owner's event is `osdfe-0x{tx_hash}-{log_index}` in the object of `upstream_account`, with the same transaction |
 An event type that is stored only inside its upstream event
(`tokenWithdrawalEvent`) appears only as a child.

### 3.5 feed

Each chain has one activity feed: the newest events of all its contract accounts, for
pages that show activity across accounts. The head (`v1/{chainId}/feed`, container kind
1) holds the newest entries, sealed chunks (`feed/{seq}`, kind 2) hold 1,000 older ones
each. The head's `Directory` record gives the number of sealed chunks and of the entries
in them under stream 7; a head without one has no chunks.

A `FeedEntry` is a reference, not a copy: the contract's address, its account type, and
the event's id, timestamp and log index. The id is in the same parts as in `Event`
(`id_prefix`, `tx_hash`, `log_index`, `id_suffix`, or `raw_id`). The event itself is in the
account object of `contract`; find it there by timestamp and id.

- Listed: events filed under an account of type split, splitV2, splitV2o1, splitV2o2,
  vesting, waterfall, liquidSplit, swapper or passThroughWallet. Events filed under
  users are not listed, and neither are `warehouseTransferEvent`,
  `warehouseReceivedTransferEvent` and `tokenWithdrawalEvent`.
- Order: oldest first, by (timestamp, log index, event id, contract). Read the head
  backwards, then the chunks from the highest number down. A feed spans chains only in
  the reader, which merges the feeds of the chains it shows by time.
- The dump import seeds a feed with the chain's newest 5,000 entries; older history is
  reachable through the account objects. The indexer appends to it in the batch that
  writes the events.
- `account_type` is the type at the time the entry was written.

## 4. Sizes

The writer keeps heads small (target 64 KiB, limit 256 KiB):

- events are sealed in chunks of 1,000; a head whose events are large is sealed earlier;
- relations are sealed in chunks of 2,000;
- a head with more than 32 frames, or more than 16 KiB of state frames, is rewritten
  with one frame per stream;
- a folded state larger than 48 KiB moves into a large state object.

These are settings of the writer, not of the format. A reader must not assume a chunk
size: the directory gives the counts.

## 5. A worked example

The head of account `0x00000000000000000000000000000000000000aa` on chain 100, key
`v1/100/a/00000000000000000000000000000000000000aa`, 190 bytes. The account is a user,
is recipient 0 of split `0x…bb` with all 1,000,000 shares, and has one event.

<!-- example:begin -->
```
53505831 01 01 0000 0000000000000000
15000000 01 00 550fdfc2
  0e 0a0c08011064186420e4e2cfaa06
26000000 02 00 da989173
  1f 0801121400000000000000000000000000000000000000bb186432030f4240
67000000 03 01 cf2aa255
  dac1c8c1249022f1e4d1f9556c4a0a82048006ab117b624a8a6e7171aa95aeae
  41850151203151d7c04b840113ec8e12e1e2cc2fcf4b2d2acec82c10623784a8
  8f92e2e22fc92f49cc71ccc9c94f4e2cc9cccf43c871703167a65408311a0006
  00
```
<!-- example:end -->

Line by line:

| Bytes | Meaning |
|---|---|
| `53505831` | magic `SPX1` |
| `01` | kind 1: head |
| `01` | format version 1 |
| `0000` | flags |
| `0000000000000000` | last batch 0: written by the dump import |
| `15000000` | frame of 21 bytes |
| `01 00` | stream 1 (state), codec 0 (stored) |
| `550fdfc2` | CRC-32 of the 15 payload bytes |
| `0e` | one record of 14 bytes |
| `0a0c 0801 1064 1864 20e4e2cfaa06` | `StateRecord{account: {type: USER, created_block: 100, latest_block: 100, latest_activity: 1700000100}}` |
| `26000000` | frame of 38 bytes |
| `02 00` | stream 2 (rel), codec 0 |
| `da989173` | CRC-32 |
| `1f` | one record of 31 bytes |
| `0801 1214…bb 1864 32030f4240` | `Relation{role: RECIPIENT, contract: 0x…bb, since_block: 100, ownership: 0x0f4240}`; `idx` is 0 and therefore absent |
| `67000000` | frame of 103 bytes |
| `03 01` | stream 3 (evt), codec 1 (raw deflate) |
| `cf2aa255` | CRC-32 of the 97 compressed bytes |
| the rest | 97 bytes that inflate to 186: one record of 184 bytes |

The event record decodes to:

```
type            RECIPIENT_ADDED
block           100
timestamp       1700000100
tx_hash         0x1111111111111111111111111111111111111111111111111111111111111111
log_index       5
id_prefix       "add-sse"
id_suffix       "-0x00000000000000000000000000000000000000aa-0"
upstream_account 0x00000000000000000000000000000000000000bb
data            ownership=1000000, totalAllocation=1000000, idx=0
```

so its id is
`add-sse-0x1111111111111111111111111111111111111111111111111111111111111111-5-0x00000000000000000000000000000000000000aa-0`
and its data string is `{"ownership":"1000000","totalAllocation":"1000000","idx":"0"}`.
In a real store this event would also carry `upstream_event`, the copy of the
`setSplitEvent` it derives from.

`splits-indexer inspect --config c.yaml <chain> <address> --raw` prints any account in
this decoded form.
