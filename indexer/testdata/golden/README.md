# Golden files

Files of a store in the format of `docs/format.md`, taken from chain base (8453) at block 70888919
with `splits-import golden --chain base`. A file with key `K` is `K.obj`, exactly as it is
stored, so this directory can be read as a folder store. `K.json` is the message of the
file in the JSON form of Protocol Buffers: field names in lower camel case, bytes in
base64, 64-bit numbers as strings, fields with their default value left out.

Of a list with many numbered files the first 3 and the last are here; the head still
names all of them.

| File | What it is |
|---|---|
| `v1/8453/a/c2d7c2d008d7fcc21fe8ebddee1cc1cc0fcb9f96` | head of a contract of type split |
| `v1/8453/a/ea04152c542afd6b99fdff840cc54014f31c9251` | head of a contract of type split_v2 |
| `v1/8453/a/d4d824e2597f347c7ccf6a060a7763936d340ca8` | head of a contract of type split_v2o1 |
| `v1/8453/a/cfa4434e22283d81a826ca1a31d7af44528e9fcb` | head of a contract of type split_v2o2 |
| `v1/8453/a/02fa29cfa0cdf8aed0029e53beaab09cf22ac551` | head of a contract of type liquid_split |
| `v1/8453/a/3511373c3c78cd04c86c87628238435d7f3e6c4f` | head of a contract of type waterfall |
| `v1/8453/a/c9a5c427ad435ae72e15e28af8f535bf60f28045` | head of a contract of type vesting |
| `v1/8453/a/693c49a6296d90e8a8936ad4836a680f551bb97d` | head of a contract of type swapper |
| `v1/8453/a/261fe804ff1f7909c27106de7030d5a33e72e1bd` | head of a contract of type pass_through_wallet |
| `v1/8453/a/1bbe055ad3204fa4468b4e6d3a3c59b9d9ac8c19` | head of a user, a member of the first split |
| `v1/8453/a/6b99b2e868b6e3b8b259e296c4c6abffbb1aab94` | head of an oracle of kind uniswap_v3_twap |
| `v1/8453/a/750d89198220a8e4aed26e3c0a44706269cc28b7` | head of an oracle of kind chainlink |
| `v1/8453/a/4ed4e862860bed51a9570b96d89af5e1b0efefed` | head of an oracle of kind unknown |
| `v1/8453/a/a187f8cbdd36d63967c33f5bd4dd4b9eca51270e` | head of an address with numbered files (type split_v2) |
| `v1/8453/a/a187f8cbdd36d63967c33f5bd4dd4b9eca51270e/e/0` | activity chunk 0 of 6 of that address |
| `v1/8453/a/a187f8cbdd36d63967c33f5bd4dd4b9eca51270e/e/1` | activity chunk 1 of 6 of that address |
| `v1/8453/a/a187f8cbdd36d63967c33f5bd4dd4b9eca51270e/e/2` | activity chunk 2 of 6 of that address |
| `v1/8453/a/a187f8cbdd36d63967c33f5bd4dd4b9eca51270e/e/5` | activity chunk 5 of 6 of that address |
| `v1/8453/a/a187f8cbdd36d63967c33f5bd4dd4b9eca51270e/ei` | index of the activity chunks of that address |
| `v1/8453/a/a187f8cbdd36d63967c33f5bd4dd4b9eca51270e/d/2` | detail of event 2 of that address (337 details) |
| `v1/8453/a/a187f8cbdd36d63967c33f5bd4dd4b9eca51270e/d/5` | detail of event 5 of that address (337 details) |
| `v1/8453/a/a187f8cbdd36d63967c33f5bd4dd4b9eca51270e/d/8` | detail of event 8 of that address (337 details) |
| `v1/8453/a/a187f8cbdd36d63967c33f5bd4dd4b9eca51270e/d/1427` | detail of event 1427 of that address (337 details) |
| `v1/8453/a/a187f8cbdd36d63967c33f5bd4dd4b9eca51270e/m/0` | members page 0 of 1 of that address |
| `v1/8453/a/a187f8cbdd36d63967c33f5bd4dd4b9eca51270e/r/0` | relations chunk 0 of 1 of that address |
| `v1/8453/a/a187f8cbdd36d63967c33f5bd4dd4b9eca51270e/t/0` | totals page 0 of 1 of that address |
| `v1/8453/feed` | feed of chain base |
| `v1/8453/feed/0` | chunk 0 of 2837 of that feed |
| `v1/8453/feed/1` | chunk 1 of 2837 of that feed |
| `v1/8453/feed/2` | chunk 2 of 2837 of that feed |
| `v1/8453/feed/2836` | chunk 2836 of 2837 of that feed |
| `v1/feed` | feed over all chains |
| `v1/status` | the status of all chains (JSON as stored) |
