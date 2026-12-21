# Contract ABIs

These files are copied unchanged from the directory `abis/` of
`github.com/0xSplits/splits-subgraph-multichain` at commit 3a87399
(Apache-2.0). The file names are kept: `abi.Embedded("PullSplit")` loads
`PullSplit.json`.

The subgraph has two ABIs of SplitMain, `ethereum.SplitMain.json` (Ethereum
mainnet: `CreateSplit` and `UpdateSplit` carry no recipients) and
`polygon.SplitMain.json` (every other chain). Its build copies one of them to
`SplitMain.json`; here both are kept under their own names.

`../testdata/subgraph.template.yaml` is the subgraph manifest of the same
commit; a test checks that every event it names exists in its ABI.
