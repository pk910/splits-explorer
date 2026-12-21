// Checks that an account page reads only its own objects from the data
// store: at most BUDGET requests to /v1/, however many recipients or related
// contracts the account has. Exits with 1 if a page goes over.
//
//   node tools/request-budget.mjs [--url http://127.0.0.1:4173] [--budget 10]
//                                 [--seconds 12] [address ...]
//
// Counted per page: requests to /v1/ (the store), and requests for
// /accounts/<address>/index.txt, which is what a link prefetch asks for.
// Needs google-chrome; serve the export first (node tools/serve.mjs).
import { parseArgs } from 'node:util'

import { launch } from './lib/cdp.mjs'

// A split with 173 recipients, and a vesting module whose beneficiary is a
// recipient of about 170 contracts.
const DEFAULT_ADDRESSES = [
  '0xd982477216daDD4C258094B071b49D17b6271d66',
  '0xfb00006fffa6397355d7eff95ec834242ae5f638',
]

const { values: options, positionals } = parseArgs({
  allowPositionals: true,
  options: {
    url: { type: 'string', default: 'http://127.0.0.1:4173' },
    budget: { type: 'string', default: '10' },
    seconds: { type: 'string', default: '12' },
    profile: { type: 'string', default: '.work/chrome-profile' },
  },
})

const budget = Number(options.budget)
const addresses = positionals.length > 0 ? positionals : DEFAULT_ADDRESSES

const page = await launch(options.profile)
let store = []
let prefetches = 0
page.on((message) => {
  if (message.method !== 'Network.requestWillBeSent') return
  const url = new URL(message.params.request.url)
  if (url.pathname.startsWith('/v1/')) store.push(url.pathname)
  if (/^\/accounts\/[^/]+\/index\.txt$/.test(url.pathname)) prefetches++
})

let failed = false
for (const address of addresses) {
  store = []
  prefetches = 0
  await page.goto(`${options.url}/accounts/${address}/`)
  await page.sleep(Number(options.seconds) * 1000)

  const own = store.filter((path) =>
    path.toLowerCase().includes(address.toLowerCase().slice(2)),
  ).length
  const over = store.length > budget
  failed ||= over
  console.log(
    `${over ? 'OVER' : 'ok  '} ${address}: ${store.length} store requests (budget ${budget}; ${own} for the address itself), ${prefetches} link prefetches`,
  )
}
page.close()
if (failed) {
  console.log('request budget: FAILED')
  process.exitCode = 1
} else {
  console.log('request budget: ok')
}
