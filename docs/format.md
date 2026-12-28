# Storage format

The store is a set of files in an object store. A page of the explorer reads the files
of the address it shows and nothing else: no file per related address, no list per
chain. The schema of the files is `proto/splits/v1/files.proto`; this document says
which files exist, what is in them and how they change.

## 1. Rules

1. The first screen of an address is one file, its head.
2. Every list has its first rows in the head and the rest in numbered files that are
   read on scroll or click.
3. A line in a list is a summary. What a click reveals is in a file of its own.
4. An event writes only to files of the addresses it involves.
5. Every file is self-contained: it has a table of the tokens it mentions.
6. A file that is served as never-changing is never written again.
7. No file a browser reads is larger than 256 KiB as stored; a head is at most 64 KiB.

## 2. Files

All keys start with `v1/`, the version of the format. `{chain}` is the chain id in
decimal, `{addr}` an address as 40 lower-case hex digits, `{n}` and `{seq}` decimal
numbers without padding.

| Key | Kind | Message | Changes | Cache |
|---|---|---|---|---|
| `v1/status` | | JSON, section 8 | after a commit, at most every 10 s | 10 s |
| `v1/feed` | 8 | `Feed` | on events of contracts on mainnets, at most every 30 s | 30 s |
| `v1/{chain}/feed` | 8 | `Feed` | on events of contracts | 30 s |
| `v1/{chain}/feed/{n}` | 9 | `FeedChunk` | until it is full | 30 s, then never-changing |
| `v1/{chain}/a/{addr}` | 1 | `Head` | on every event of the address | 30 s |
| `v1/{chain}/a/{addr}/e/{n}` | 2 | `ActivityChunk` | until it is full | 30 s, then never-changing |
| `v1/{chain}/a/{addr}/ei` | 3 | `ActivityIndex` | when a chunk is started | 30 s |
| `v1/{chain}/a/{addr}/d/{seq}` | 4 | `Detail` | never | never-changing |
| `v1/{chain}/p/{batch}/{n}` | 10 | detail pack, section 4 | never | never-changing |
| `v1/{chain}/a/{addr}/m/{n}` | 5 | `MembersPage` | when members or what they earned change | 30 s |
| `v1/{chain}/a/{addr}/r/{n}` | 6 | `RelationsChunk` | when a relation in it is added, ends or changes its share | 30 s |
| `v1/{chain}/a/{addr}/t/{n}` | 7 | `TotalsPage` | when a total in it changes | 30 s |
| `v1/{chain}/c/{series}` | 13 | `ContractList`, section 5c | when a contract of the series is created | 30 s |
| `v1/{chain}/c/{series}/{n}` | 14 | `ContractPage`, section 5c | until it is full | 30 s, then never-changing |
| `v1/{chain}/tokens` | 12 | `Tokens`, section 5b | when the indexer meets a new token | 5 min |
| `v1/{chain}/tokens/{n}` | 12 | `Tokens`, section 5b | the same | 5 min |
| `v1/{chain}/prices` | 11 | `Prices`, section 5a | after a round of price requests, if it differs | 5 min |
| `v1/{chain}/prices/{n}` | 11 | `Prices`, section 5a | the same | 5 min |
| `v1/{chain}/x/...` | | the indexer's own state, section 9 | | not readable without credentials |

An address that has no head answers 403 to a browser: there is nothing about it.

### Encoding

Every file except `v1/status` is

```
byte 0-1   magic "SX" (0x53 0x58)
byte 2     kind, as in the table
byte 3     version of the format, 1
byte 4-    one Protocol Buffers message, compressed with raw deflate (RFC 1951)
```

A file is read whole and written whole. The same content always gives the same bytes.
The one exception is a detail pack (kind 10): behind its header it holds many detail
files, each with a header of its own, and a reader fetches one of them by its bytes.

Conventions of the messages: addresses are 20 bytes and hashes 32 bytes; amounts are
big-endian bytes without leading zeros, empty for zero; where an amount can be below
zero a flag next to it says so; block numbers and event numbers count from 0; times are
Unix seconds; enum value 0 means "unspecified".

### Tokens

Every file has a table `tokens` with the address, symbol and decimals of each token it
mentions. Everywhere else in the file a token is the position of its entry in that
table, from 0. Positions mean nothing outside the file. Symbol and decimals are absent
where the token contract does not answer. A symbol is the first 32
characters of what the token answers. The indexer reads a token it knows again about
once a month, when the token appears in a batch, so a token that was renamed gets its
new symbol; a file written before keeps the old one until it is next written.

### Order

Within every file, rows that have an age are listed the newest first: activity lines,
relations, feed lines. Numbered files of these lists count from the oldest: file 0
holds the oldest rows. Reading the head and then the files from the highest number
down gives the whole list, the newest first, by concatenation.

## 3. The head

`Head` has these parts. A part is absent if the address has nothing of it.

| Part | Content | In the head |
|---|---|---|
| `account` | account type, parent kind, block of creation | |
| contract settings | one of `split`, `liquid_split`, `waterfall`, `vesting`, `swapper`, `pass_through_wallet`, `oracle` (section 4) | all of it |
| `tokens` | the token table of the file | |
| `totals` | sums per token | the 50 most recently changed |
| `members` | recipients of a split, holders of a liquid split | the 10 with the largest shares |
| `relations` | roles of the address in contracts | the newest 25 |
| `activity` | the log of the address | the newest 25 to 64 lines |

Every list part says how many rows there are in all and how many numbered files hold
them, so a reader never asks for a file that does not exist.

An address has an `account` part if the protocol knows it as an account: a contract of
the protocol, or a user that took part in its accounting. An address that only holds a
role or only has log lines has a head without it. An oracle has the account type
`ORACLE`.

### Totals

A `Total` is, for one token: what the address earned from contracts, what it withdrew,
what it holds inside SplitMain and inside the warehouse, and, for a contract, what it
distributed. `changed_block` is the block of the last change of any of them. A liquid
split carries as `distributed` what the split behind it distributed.

The head has the 50 most recently changed totals, ties ordered by token address. If
there are more than 50, the `t/` files hold all of them, the head's included, ordered
by token address, 500 to a file; `totals.pages` is the number of files.

### Members

A `Member` is a recipient of a split or a holder of a liquid split: address, account
type, share, position in the contract's list, and what the address earned from the
contract per token. For a liquid split, earned is what the address earned from the
split behind it. The share is the number the contract holds, not a percentage: the
allocation of a recipient, the holding of a holder.

An address that is no longer a member but earned from the contract stays in the list
with `former` set and no share. `members.count` counts current members,
`members.entries` all rows; `members.total_share` is the sum of the shares of the
current members, the whole that a share is a part of.

Rows are ordered: current members before former ones, the largest share first, then by
address and position. The head has the first 10 rows, with earned amounts only in the
tokens of the head's totals. If that leaves anything out (more than 10 rows, or an
earned amount in another token), the `m/` files hold all rows with all amounts, in the
same order; a file is closed at 250 rows or 48 KiB of encoded rows. `members.pages` is
the number of files; with 0 the head has everything.

### Relations

A `Relation` is one period in which the address held a role in a contract: the
contract, its account type and parent kind, the role, the position in the contract's
list, for recipients and holders the share and the total it is a part of, and the block
in which the role began. When the role ends the relation is marked `ended` where it
stands; it is not removed. An address that gets the same role again gets a new
relation.

Nothing in a relation changes while the contract is used. A change of the shares of a
split or liquid split updates `share` and `share_total` of its members' relations; fee,
pause state and balances are in the contract's own head.

The roles a contract gives:

| Contract | Roles |
|---|---|
| split | controller, pending controller (not the zero address); each recipient |
| liquid split | each holder |
| waterfall | recipient of other tokens (not the zero address); the recipient of each tranche |
| vesting | beneficiary |
| swapper | owner (not the zero address), beneficiary |
| pass-through wallet | owner (not the zero address), pass-through account |

Relations are numbered from 0 in the order they began; relations that began in the same
block are ordered by contract address, role and position. The head has the newest 25.
Relation number `k` below those is in file `r/{k / 500}`, so a relation never moves
from one file to another. `relations.count` is the number of relations, ended ones
included, and `relations.chunks` the number of files.

### Activity

Each address has one log. Events are numbered from 0 in the order they happened; a
number is never reused or changed. `activity.next` is the number of events.

A `Line` is the summary of one event: its number, kind, block, time, transaction hash
and log index, and what the kind shows. The comment of each `EventKind` in the schema
says in whose log the line stands and which fields it fills. `contract` is set on lines
in the log of an address other than the contract the event belongs to; `party` is the
other address of the event. Account types on a line are those at the time it was
written.

Lines of one address are ordered by block and log index; the lines one log gives an
address are ordered by kind, position and content.

A line that has a detail names it in one of two ways, never both:

- `detail` is set: the detail is the file `d/{seq}` of the address whose log the line
  is in. The indexer no longer writes details this way; lines that say so keep their
  files.
- `detail_at` is present: the detail is a slice of the detail pack
  `v1/{chain}/p/{batch}/{pack}`, `length` bytes from byte `offset` of the object. A
  browser reads it with `Range: bytes={offset}-{offset+length-1}`. The slice is byte for
  byte a detail file: header with kind 4 and one compressed `Detail`.

A detail pack is the header with kind 10 followed by the details of one batch of the
chain, back to back, of all addresses; it has no index, the lines say where each detail
is. A batch whose details exceed 4 MiB continues in pack `n+1`. A pack is written
before any file with a line that points into it and is never read whole by a browser.
`{batch}` is the number of the indexer's batch; an import from a dump stores each
detail as a file.

The detail holds what a click on the line reveals:

| Kind | Detail |
|---|---|
| split created or updated | `SplitChange`: members added, with share and position, and removed |
| distribution, waterfall payout | `Distribution`: each recipient and amount |
| withdrawal, pass-through funds | `Amounts`: all tokens and amounts, when there are more than four |
| diversifier funds swapped | `Swaps`: each swap |
| wallet calls executed | `Calls`: each call |

A line holds up to four token amounts itself. A detail is written once, together with
its line, and only if there is something to list.

An event has a line in the log of an address only if the page of that kind of account
lists it. What an event changes in the totals and members of an address it changes
whether or not it is listed.

| Account type | Events listed |
|---|---|
| user, and an address that is no account | withdrawals; what it received from a split, as a distributor, from a vesting module, a waterfall, a swapper, a pass-through wallet or a diversifier's swap; being added to or removed from a split, a waterfall, a swapper or a liquid split; control transfers from and to it |
| split | created or updated, distributions, control transfers; from v2 on also pausing and changes of the distributor fee |
| liquid split | created, token transfers |
| vesting | module created, stream created, funds released |
| waterfall | created, payouts, recovery of other tokens |
| swapper | created, changes of beneficiary, token, oracle and offer factors, swaps |
| pass-through wallet | created, change of the pass-through account, funds passed on, diversifier swaps |

A split that receives from another split, for example, has that in its totals and not
in its log. Ownership transfers of v2 contracts, calls a wallet executed and settings of
the warehouse are listed nowhere. Transfers between accounts inside the warehouse have
no line. The feeds hold the lines of contracts, so the same holds for them.

**Chunks.** The head holds the newest lines. When it holds more than 64 lines, or more
than 8 KiB of encoded lines, the oldest are moved to the open chunk until 25 remain. A
chunk is full at 250 lines or 32 KiB of encoded lines; the next line that is moved
starts a new chunk. The rules are applied line by line, so the files of a log depend on
its events alone. Sizes of lines are measured on the encoded message without token
positions, before compression.

A chunk that is full is written one last time and from then on served as
never-changing. `activity.chunks` is the number of chunks; all but the last are full.

**Index.** `ei` has one entry per chunk: the number and time of its oldest event. To
show event number `s`, or the events of a date, a reader finds the chunk there.

## 4. Contract settings

| Type | Fields |
|---|---|
| split | controller (v1) or owner (v2), pending controller, distributor fee, paused, push or pull, creator, total allocation, the liquid split it pays out for, whether its recipients are unknown |
| liquid split | the split behind it, distributor fee, created by the factory or not |
| waterfall | token, total claimed, recipient of other tokens, tranches (start, size, claimed, recipient and its type) |
| vesting | beneficiary and its type, period, streams (id, token, total, start, claimed) |
| swapper | owner, beneficiary, output token, oracle, default offer factor, pair overrides, paused, swap totals |
| pass-through wallet | owner, pass-through account and its type, paused, swap totals |
| oracle | kind, owner, paused, default period or sequencer feed, pairs with their settings |

Swap totals are, per input token, the amount that went in and the amounts that came out
per output token, over everything the swapper or wallet ever swapped.

The members of a split or liquid split and their number are in the `members` part. The
recipients of a split are unknown where they could not be recovered from the chain; such
a split has no members.

All settings of a contract are in its head. A contract whose settings do not fit the
head's limit cannot be stored; the importer and the indexer fail and name it.

## 5. Feeds

`v1/{chain}/feed` holds the newest lines of the logs of contracts on the chain. A
`FeedLine` is the line as it stands in the contract's log, with the contract's address
and account type; its `seq` is the event number there, so the detail of a feed line
with `detail` set is `a/{contract}/d/{seq}`. One with `detail_at` points into a pack
of the line's chain like any other line. Lines are ordered by block, log index, contract and event
number.

When the feed holds more than 100 lines, the oldest are moved to the open chunk until
50 remain. Chunks fill and are numbered like those of an address's log; `chunks` is
their number.

`v1/feed` holds the newest 50 lines of all mainnet chains, each with its chain id,
ordered by time, then chain id. It has no chunks. Testnets (Sepolia, Base Sepolia,
Hoodi, Holesky, Optimism Sepolia, Zora Sepolia) are not in it: a testnet with events in
every block would leave no room for the rest. Their lines are in their own
`v1/{chain}/feed`, which a client reads when it is asked for testnets.

## 4a. Hinted tokens

A token that reaches a contract by a plain transfer appears in no event the indexer
follows. A visitor whose browser finds such a balance reports it (section 11); the
indexer checks the report on chain and then lists the token for the contract:

- The contract gets a `Total` for the token with every sum empty, `hinted` (field 12)
  set and `changed_block` the finalized block at which the indexer read a balance above
  zero. It counts in `totals.count` and sorts like any total: by `changed_block`, the
  most recent first, so it stands in the head among the totals changed around the time
  it was verified.
- "Held, nothing recorded" is exactly that: `hinted` set, no `earned`, `withdrawn`,
  `distributed` or balance. The file says that the contract held the token at that
  block, not how much; a page reads the balance from the chain as it does for every
  token the file names.
- Once listed, the token stays, also when the balance goes back to zero. The first
  event of the contract that changes a sum of the token clears `hinted`; the row is
  then an ordinary total.
- A token the chain's registry did not know is registered with the symbol and decimals
  it answers, like a token met in an event, and is asked about in the price loop from
  then on. Whether it has a price plays no part.
- A contract holds at most 50 totals with `hinted` set. A report beyond that is turned
  down; none replaces another.
- The row is written with the next batch of the chain, so it appears when the chain
  next advances: within a poll interval plus the time to the next finalized block.

## 5a. Prices

`v1/{chain}/prices` holds the US dollar prices of the tokens of a mainnet chain that the
indexer knows and a price service has a price for. The indexer asks the services in
rounds a few minutes apart and writes the file after a round if it differs. Testnets
have no such file; a chain without any priced token has none either (403).

An address that stands for the native currency under another name (see section 5b) has
no entry: the price of the native token is that of the zero address.

`Prices` carries `time`, the Unix seconds of the round, and the entries ordered by token
address. A `Price` is:

| Field | |
|---|---|
| `token` | address of the token, 20 bytes; 20 zero bytes for the native token of the chain |
| `usd` | price of one whole token in US dollars, a double above zero |
| `age` | seconds between reading this price and `time`; zero for a price of this round |
| `source` | 1: DefiLlama (coins.llama.fi), 2: CoinGecko (api.coingecko.com), 3: DexScreener (api.dexscreener.com), the price in a pool of a decentralized exchange |

A token that is not listed has no price: no source knows it, or none has returned a
price for several rounds. While a source cannot be reached, the last price of a token
stays, with its growing `age`.

**Pages.** With `page_bits` zero the file lists every price of the chain. When that
would exceed 64 KiB, the file lists none and sets `page_bits` to k: the price of a
token is then in `v1/{chain}/prices/{n}`, where n is the first k bits of the token's
address read as a number (k = 2: the two highest bits of the first byte, pages 0 to 3).
A page is a `Prices` with the same `time`, `page_bits` zero and its entries in order.
A reader always reads `v1/{chain}/prices` first. The pages are written before the file
that names them.

A token is asked about at DefiLlama, then DexScreener, then CoinGecko, at the next only
when the one before has no price for it. A listed price has passed these checks: it is
a finite number above zero and not above 10^12; a price from DefiLlama comes with a confidence of at least
0.9 (below that DefiLlama itself doubts it); a price from DexScreener is that of a pool
holding at least 25,000 US dollars (the indexer's setting) that trades the token
against one DefiLlama or CoinGecko prices, since anyone can open a pool for a made-up
token; a price from CoinGecko comes with at least 10,000 US dollars traded in 24 hours
(the indexer's setting), since a listing nobody trades has a price all the same. The file carries no
confidence: a reader takes every listed price as good.

Prices come from the public, keyless interfaces of the two services; see the README for
what they state about their use.

## 5b. Token list

`v1/{chain}/tokens` lists every token the indexer knows on a chain, mainnet or
testnet: each `Token` with its address and the symbol and decimals it answers, where it
answers. The native token of the chain is the zero address. Another address that stands for the
native currency (the Splits warehouse's `0xEeee…EEeE`, or a contract of the chain that
mirrors native balances) is listed, if a file names it, with the native token's symbol
and decimals. Entries are ordered by address. `count` is the number of tokens of the chain, the same in every file of the
list. A chain that knows no token has no list.

The list is paged like the prices: with `page_bits` zero the file lists every token;
when that would exceed 64 KiB it lists none, sets `page_bits` to k, and a token is in
`v1/{chain}/tokens/{n}`, n being the first k bits of its address read as a number. A
page has `page_bits` zero and the same `count`. A reader reads `v1/{chain}/tokens`
first; the pages are written before it.

The indexer writes the files that differ from the store when it starts and after a
batch in which it met a new token. With `v1/{chain}/prices`, which is ordered and paged
the same way, the list gives every known token and its price where it has one.

## 5c. Contract lists

`v1/{chain}/c/{series}` lists the contracts of a chain in the order they were created,
for every chain, testnets and frozen ones included. There is one series for all
contracts, `all`, and one for each type the store tells apart:

| Series | Type (`AccountType`) |
|---|---|
| `split` | 2, a split of SplitMain (v1) |
| `split-v2`, `split-v2o1`, `split-v2o2` | 3, 4, 5: a v2 split wallet of the 2.0, 2.1 and 2.2 factories. Push and pull splits are not told apart |
| `vesting` | 6 |
| `waterfall` | 7 |
| `liquid-split` | 8 |
| `swapper` | 9 |
| `pass-through-wallet` | 10; a diversifier is a pass-through wallet and not told apart |

Oracles are in no list. A series without a contract has no files (403).

The index `ContractList` holds `count`, the number of contracts of the series,
`page_size` (1000) and `pages`. The contracts are in pages `c/{series}/{n}`: page 0
holds the oldest `page_size` contracts, the last page, `pages - 1`, the newest and
fewer than a full page unless it just filled. A page that is full is never written
again and is served as never-changing; only the last page and the index change. So a
reader that wants the newest contracts reads the index, then page `pages - 1`, then the
pages before it.

A `ContractPage` lists its contracts the newest first, each with `address`, `type` and
`created_block`. `newest_time` and `oldest_time` are the times of the blocks of its
first and its last entry, in Unix seconds; the time of an entry between them is
reckoned from its block's place between those two blocks. The times of the pages of
`all` are read from the chain, those of a type's pages are reckoned from them and can
be off by minutes. Both are zero for a chain the indexer has no endpoint for (a frozen
chain): there the block is all there is.

The order is that of the blocks for the contracts the lists were first made from, and
the order in which the indexer met them for all later ones, which is that of their
blocks as well. An address is listed once, with the type it was first given.

The indexer writes the lists from its registry when it starts and after a batch that
created a contract: the last page and the index of `all` and of each type that got a
contract, and one more page for every thousand contracts a batch created.

## 6. Size limits

Sizes are those of the stored file. "Aimed at" is where the layout moves entries on to
the next file. The limit is the size no file of a kind should have: the layout stays
below it in every case it foresees, and a reader may count on it in the normal case.
It is not a guarantee. A file that exceeds it all the same (a list inside a head that
nobody bounded, a detail carrying very large call data) is written and must still be
read; the indexer reports each such file in its log and counts them in the status
(`oversized`). Refusing to write it would stop the whole chain.

| File | Aimed at | Limit |
|---|---|---|
| head | 32 KiB | 64 KiB |
| activity chunk, feed chunk, relations chunk | 32 KiB | 256 KiB |
| members page, totals page | 64 KiB | 256 KiB |
| detail, activity index, feed | | 256 KiB |
| detail pack | | 4 MiB |
| prices, token list, contract page | 64 KiB | 256 KiB |

## 7. What an event writes

| Event | Files written |
|---|---|
| event of a contract with no other party | the contract's head; when lines move, its open chunk and, for a new chunk, `ei` |
| distribution to N recipients | the split's head, its detail in the batch's pack, its `m/` files if it has any, each recipient's head |
| split update | the split's head, its detail in the batch's pack, its `m/` files, the head or `r/` file of each address added, removed or changed in share |
| an address gains a role | its head; with more than 25 relations, also its newest `r/` file |
| a user address becomes a contract | the files that show its type: those of the contracts it has a role in. Once per address. |

## 8. Status

`v1/status` is JSON:

```json
{"version":1,"chains":[
  {"id":1,"name":"mainnet","block":21000000,"blockTime":1730000000,"commitTime":1730000100,"frozen":false}
]}
```

One entry per chain, ordered by id. `block` is the last block the files reflect,
`blockTime` its time, `commitTime` when the store last took in a batch of the chain.
A frozen chain is in the store but no longer followed.

A running indexer adds parts that are not about a chain. A reader must expect each of
them to be absent: a status written by an import has none, and an indexer has only the
parts it uses. All times are Unix seconds.

```json
{"version":1,"chains":[...],
 "indexer":{"version":"e6e5efa","started":1766500000,"time":1766503600},
 "prices":{"time":1766503500,"defiLlama":1766503480,"dexScreener":1766503470,"coinGecko":1766503490},
 "hints":{"pulled":1766503560,"checked":1766400000,"pending":0,"waiting":0},
 "cache":{"writeFailures":0},
 "oversized":0}
```

| Field | |
|---|---|
| `indexer.version` | the build that writes the status |
| `indexer.started` | when the process started; one that keeps restarting shows by a start that is always recent |
| `indexer.time` | when this status was written. A running indexer writes it at least once a minute, also when nothing changed, so a time older than a few minutes says the indexer does not run or cannot write |
| `prices.time` | when the price files were last written after a round of requests; zero if not since the start. Absent while no prices are kept |
| `prices.defiLlama`, `prices.dexScreener`, `prices.coinGecko` | when each service last answered a request; absent for a service that is switched off or has not answered since the start |
| `hints.pulled` | when the receiver of reports of held tokens last answered the indexer; zero if not since the start. Absent while no reports are taken |
| `hints.checked` | when a report was last checked on chain; zero if none since the start, which is the normal state while nobody reports |
| `hints.pending`, `hints.waiting` | reports waiting to be checked, and checked reports waiting for the next batch of their chain |
| `cache.writeFailures` | files the indexer could not write to its local cache since the start; a number that grows says the cache's disk is full. Absent without a cache |
| `oversized` | files written since the start although they were above the limit of their kind (section 6); absent while zero |

A chain that stands still shows in its own entry: `block` and `blockTime` stop while
`indexer.time` goes on.

## 9. The indexer's own state

Keys under `v1/{chain}/x/` are written without the public-read grant. The schema is
`proto/splits/v1/state.proto`.

| Key | Kind | Content |
|---|---|---|
| `x/cursor` | | JSON: last block and its time, number and time of the last batch, frozen flag, number of catalog chunks |
| `x/contracts/{n}` | 16 | followed contracts: address, account type, block of creation, oracle kind |
| `x/tokens/{n}` | 17 | what is known about tokens: symbol and decimals |
| `x/j/{batch}` | 18 | journal of a batch: every file it writes or removes; exists only while the batch is being written |

The two catalog lists only grow; 5,000 entries to a chunk, the last one rewritten when
entries are added, a later entry for an address replacing an earlier one.

**Writing.** A batch is the events of a range of blocks. Its files are computed, the
journal is written, the files are written (numbered files before the head or feed that
counts them), then the cursor, then the journal is deleted. The cursor is the last
entry of the journal. Every entry replaces a whole file, so applying a journal twice
gives the same store. A batch that was interrupted is applied again from its journal;
a journal that outlived its cursor is deleted. A journal holds at most 32 MiB of files;
a range of blocks that gives more is cut in half.

`v1/status` and `v1/feed` are not part of a batch. The process rewrites them from what
it holds after commits, at most every 10 s and 30 s.

Files a browser reads are written with the `public-read` grant and the cache lifetime
of the table in section 2.

## 10. Reading

| Page | Files on first load |
|---|---|
| account page, any type | head, status |
| swapper | also its oracle's head |
| diversifier | the wallet, its split, that split's swappers and their oracles |
| hover preview | the hovered address's head |
| explore | the feed over all chains, status; one chain selected: that chain's feed |
| home with a wallet | the wallet's head on each selected chain, status |
| search | one head per chain |

Scrolling a log reads chunk `chunks - 1`, then `chunks - 2`, and so on. A list of all
members replaces the head's rows by the `m/` files from 0 up; a list of all totals by
the `t/` files.

## 11. Reporting a held token

The web server of the site takes reports at `POST /api/hint`, same origin as the pages.
The scripts are in `deploy/api/`.

```
POST /api/hint
Content-Type: application/json

{"chain": 1, "contract": "0x<40 hex digits>", "tokens": ["0x<40 hex digits>", ...]}
```

- `chain`: the id of a mainnet chain the site is configured with. `tokens`: 1 to 50
  addresses. The body is at most 8 KiB. Hex digits in either case.
- `204` with no body for every well-formed report, whether it was new, known or
  dropped because the queue is full: the answer says nothing about the store.
- `400` malformed body or values, `405` another method, `413` body too large, `415`
  another content type, `429` with `Retry-After` when the caller is over the pace (20
  reports per 10 minutes per client address, an IPv6 address counted by its /64).

A report is a claim, not data. The indexer takes the reports over and checks each
pair, dropping it at the first check that fails: the chain is a mainnet it indexes;
the contract is a contract account of the store, not a user; the token is not listed
for the contract yet and the contract has room for another hinted token; the token
answers `symbol()` and `decimals()`; `balanceOf(contract)` at the finalized block is
above zero and is not the contract's native balance. That last check, and a list of
known addresses per chain that is refused before any read, keep out the contracts some
chains have that show an account's balance of the native currency as the balance of a
token (the OP stack's `0xDeadDeAd…0000`, Polygon's `0x…1010`): such an address is the
native token under another name, and listing it would count the native balance twice. These reads go to public endpoints named in the indexer's configuration at
a fixed small pace, never to its keyed ones. A pair that fails is not checked again
for a week.

The indexer reads the queue with `GET /api/hints?after=<id>&limit=<n>` and removes what
it has taken with `POST /api/hints/ack`; both need the shared token of the receiver's
configuration and are meant to be reachable from the indexer's host only.
