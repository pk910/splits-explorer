# Golden files

Real objects of the imported Splits snapshot (dump of 2026-12-15), for testing
other readers of the SPX format against the Go reference implementation.

Each object sits under its store key with a suffix: `.spx` for SPX containers,
`.json` for the manifest and cursors. Next to each account head,
`<address>.inspect.json` is what `splits-indexer inspect <chain> <address>
--events 1200 --raw` prints: the folded state, the folded relations, and the
newest 1,200 events, newest first. 1,200 is more than one sealed chunk, so a
reader has to cross from the head into a chunk.

Regenerate with `splits-import golden --config <store config> <chain>:<address>...`.

| Chain | Address | What it is |
|---|---|---|
| optimism (10) | `0x0b4948450841127fbafeddbb781eab9b6e68dc62` | v1 split |
| optimism | `0x843429422ebeec7aaefe8b244f334783007a3a4a` | v2 push split |
| optimism | `0x8b3873f461afa17d769e33ea89fd3a6f0d4eb73f` | v2 pull split |
| base (8453) | `0xddd08d539a0ee579691f5fdd3035f106b63642d3` | split with 2,000 recipients; its two events are sealed early because of their size |
| optimism | `0x8904d1fbfc9c88792aaae8f452ac57e1ba2130fc` | waterfall |
| optimism | `0x00555f4102094ab80bc250f32d8ec0326e9e981a` | vesting module |
| optimism | `0x5c64dee7379fc1724ad6e450b1658010b24b01c6` | liquid split |
| optimism | `0x71afe01187e7e865e3c59e1237f9ffaa5e2efad1` | swapper |
| optimism | `0x86a4da02e3a22d3647001a7a713c7728067a592d` | pass-through wallet |
| xdai (100) | `0x38c7720238a2c123814aaf1a3d0e31e0093af046` | user with nine relations |
| optimism | `0x57ab1bb893577b2e3f91f979855ec6d913d643ef` | user with 1,168 events: one sealed event chunk, 139 relations |
| mainnet (1) | `0x0000000000000000000000000000000000000000` | the zero address: a large state object, eight sealed event chunks, negative amounts |

Per chain named above there is also its activity feed: `feed.spx` with its sealed
chunks `feed/{seq}.spx`, and `feed.inspect.json`, what `splits-indexer inspect <chain>
feed --events 1200` prints (newest entries first). The Optimism feed has four
sealed chunks; the accounts of its five newest entries are included (v1 splits
`0xf3f8ac29…`, `0x5db505e9…`, `0xb6092084…`, `0xd108d1e9…`, `0x329f6963…`), so that
entries can be resolved to events. The xdai feed is a head without chunks.

Also here: `v1/manifest.json`, and per chain named above `cursor.json` and the
token registry (`reg/tokens.spx`, with sealed chunks where it has them).
