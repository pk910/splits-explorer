// Checks the Splits SDK's own GraphQL requests, which this client answers in
// the page (src/gql/local-fetch.ts). The SDK is run twice, once against the
// original server and once against the fetch wrapper over the object store,
// and what it returns is compared.
//
//   node --import ./tools/test-loader.mjs tools/parity/sdk.ts [--chain 1] [--per-type 3]
//
// The SDK reads GraphQL data in five places: a v1 split distribution without
// split fields, the v1 "distribute and withdraw for all", a liquid split
// distribution, waterfall metadata and swapper metadata. Each is exercised
// through the call data the SDK builds, or through its metadata call where
// building call data would need a chain.
import { SplitsClient } from '@0xsplits/splits-sdk'
import { execFileSync } from 'node:child_process'
import { parseArgs } from 'node:util'
import { createPublicClient, createWalletClient, http } from 'viem'
import { generatePrivateKey, privateKeyToAccount } from 'viem/accounts'
import { mainnet } from 'viem/chains'

const { values: options } = parseArgs({
  options: {
    server: { type: 'string', default: 'http://127.0.0.1:18080/graphql' },
    store: { type: 'string', default: 'https://splits-explorer.pk910.de/v1' },
    // The SDK reads token symbols and the like on chain while it builds its
    // answers. Default: the public endpoint viem lists for Ethereum.
    rpc: { type: 'string' },
    'per-type': { type: 'string', default: '3' },
    postgres: { type: 'string', default: 'splits-parity-postgres-1' },
  },
})

const ZERO = '0x0000000000000000000000000000000000000000'
const DISTRIBUTOR = '0x00000000000000000000000000000000000000d1'
const ORIGIN = 'http://explorer.local'

const sample = (table: string, where = 'true'): string[] =>
  execFileSync(
    'docker',
    [
      'exec',
      options.postgres,
      'psql',
      '-U',
      'explorer',
      '-d',
      'explorer',
      '-At',
      '-c',
      `select id from ${table} where _gs_chain = 'mainnet' and ${where}
       order by md5(id) limit ${Number(options['per-type'])}`,
    ],
    { encoding: 'utf8' },
  )
    .split('\n')
    .filter((line) => line !== '')

const text = (value: unknown): string =>
  JSON.stringify(
    value,
    (_, inner) => (typeof inner === 'bigint' ? `${inner}n` : inner),
    1,
  )

// Lists the SDK returns in the order the server gave them, which has none.
const sorted = (value: unknown): unknown => {
  if (Array.isArray(value)) {
    return value.map(sorted).sort((a, b) => (text(a) < text(b) ? -1 : 1))
  }
  if (typeof value === 'object' && value !== null) {
    return Object.fromEntries(
      Object.entries(value)
        .sort(([a], [b]) => (a < b ? -1 : 1))
        .map(([key, inner]) => [key, sorted(inner)]),
    )
  }
  return value
}

type Check = {
  path: string
  address: string
  call: (client: SplitsClient) => Promise<unknown>
  // Call data is compared as it is: the order of its arguments matters on
  // chain. Metadata lists are compared as sets.
  exact: boolean
}

const main = async () => {
  // The fetch wrapper is written for a browser.
  process.env.NEXT_PUBLIC_DATA_URL = options.store
  const globals = globalThis as { window?: unknown; location?: unknown }
  globals.window = globalThis
  globals.location = { origin: ORIGIN }
  const { installLocalGraphql } = await import('~/gql/local-fetch')
  const { LOCAL_GRAPHQL_PATH } = await import('~/config')
  installLocalGraphql()

  const chainId = mainnet.id
  const transport = http(options.rpc)
  const publicClient = createPublicClient({ chain: mainnet, transport })
  // The SDK wants a wallet for some call data. Nothing is ever signed or
  // sent: the key is made up on the spot.
  const walletClient = createWalletClient({
    account: privateKeyToAccount(generatePrivateKey()),
    chain: mainnet,
    transport,
  })
  const clientFor = (serverURL: string) =>
    new SplitsClient({
      chainId,
      publicClient,
      walletClient,
      apiConfig: { apiKey: 'local', serverURL },
    })
  const original = clientFor(options.server)
  const ours = clientFor(`${ORIGIN}${LOCAL_GRAPHQL_PATH}`)

  const checks: Check[] = [
    ...sample('accounts', "type = 'split'").flatMap((address) => [
      {
        path: 'v1 split: distributeToken call data',
        address,
        exact: true,
        call: (client: SplitsClient) =>
          client.splitV1!.callData.distributeToken({
            splitAddress: address,
            token: ZERO,
            distributorAddress: DISTRIBUTOR,
          }),
      },
      {
        path: 'v1 split: batchDistributeAndWithdrawForAll call data',
        address,
        exact: true,
        call: (client: SplitsClient) =>
          client.splitV1!.callData.batchDistributeAndWithdrawForAll({
            splitAddress: address,
            tokens: [ZERO],
            distributorAddress: DISTRIBUTOR,
          }),
      },
    ]),
    ...sample('liquid_splits').map((address) => ({
      path: 'liquid split: distributeToken call data',
      address,
      exact: true,
      call: (client: SplitsClient) =>
        client.liquidSplits!.callData.distributeToken({
          liquidSplitAddress: address,
          token: ZERO,
          distributorAddress: DISTRIBUTOR,
        }),
    })),
    ...sample('waterfall_modules').map((address) => ({
      path: 'waterfall: metadata',
      address,
      exact: false,
      call: (client: SplitsClient) =>
        client.dataClient!.getWaterfallMetadata({
          chainId,
          waterfallModuleAddress: address,
        }),
    })),
    ...sample('swappers').map((address) => ({
      path: 'swapper: metadata',
      address,
      exact: false,
      call: (client: SplitsClient) =>
        client.dataClient!.getSwapperMetadata({
          chainId,
          swapperAddress: address,
        }),
    })),
  ]

  const settle = async (call: Promise<unknown>) => {
    try {
      return { value: await call }
    } catch (error) {
      return { error: String(error) }
    }
  }

  type Count = { same: number; sameError: number; different: number }
  const counts = new Map<string, Count>()
  for (const check of checks) {
    const a = await settle(check.call(original))
    const b = await settle(check.call(ours))
    const same = check.exact
      ? text(a) === text(b)
      : text(sorted(a)) === text(sorted(b))
    const count = counts.get(check.path) ?? {
      same: 0,
      sameError: 0,
      different: 0,
    }
    counts.set(check.path, count)
    if (same && !('error' in a)) {
      count.same++
    } else if (same) {
      // The SDK fails the same way on both sides, for example on a liquid
      // split whose split the dump does not have.
      count.sameError++
      console.log(`same error  ${check.path} ${check.address}: ${a.error}`)
    } else {
      count.different++
      console.log(`DIFFERENT   ${check.path} ${check.address}`)
      console.log(`  original: ${text(a).replace(/\s+/g, ' ').slice(0, 300)}`)
      console.log(`  store:    ${text(b).replace(/\s+/g, ' ').slice(0, 300)}`)
    }
  }

  console.log(
    `\nSDK paths on Ethereum: original server ${options.server}, store ${options.store}`,
  )
  let passed = true
  counts.forEach(({ same, sameError, different }, path) => {
    // A path that never got as far as an answer has not been checked.
    if (different > 0 || same === 0) passed = false
    console.log(
      `  ${path.padEnd(52)} same ${same}  same error ${sameError}  different ${different}`,
    )
  })
  console.log(passed ? 'sdk paths: PASS' : 'sdk paths: FAIL')
  process.exitCode = passed ? 0 : 1
}

main().catch((error) => {
  console.error(error)
  process.exitCode = 2
})
