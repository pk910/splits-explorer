// Checks that an account page reads only its own objects from the data
// store: at most BUDGET requests to /v1/ and 300 KiB before any click, however many
// recipients or related contracts the account has, and that the preview
// shown on hovering an address reads one object. Exits with 1 otherwise.
//
//   node tools/request-budget.mjs [--url http://127.0.0.1:4173] [--budget 10] [--kib 300]
//                                 [--seconds 12] [address[@chainId] ...]
//
// Counted per page: requests to /v1/ (the store), and requests for
// /accounts/<address>/index.txt, which is what a link prefetch asks for.
// Needs google-chrome; serve the export first (node tools/serve.mjs).
import { parseArgs } from 'node:util'

import { launch } from './lib/cdp.mjs'

// The pages the budget is checked on: label, address and, where it is not
// Ethereum, the chain id. Each is the heavy case of its kind.
const DEFAULT_PAGES = [
  ['split, 173 recipients', '0xd982477216daDD4C258094B071b49D17b6271d66'],
  // A wallet that passes on to the split above.
  ['pass-through wallet', '0x2e1a2823b6e65e6ac46bad6e0cc4096976fc265e'],
  // The address with the most relations of all: recipient of 63,933 splits
  // on Base, its relations spread over about 32 sealed chunks.
  [
    'address in 63,933 splits',
    '0x735a2ea69997e668dd0f4b2a30ffa9f01e045072',
    8453,
  ],
  // A user who receives from 139 contracts, on Optimism.
  ['user, 139 relations', '0x57ab1bb893577b2e3f91f979855ec6d913d643ef', 10],
  ['vesting module', '0xfb00006fffa6397355d7eff95ec834242ae5f638'],
  ['liquid split', '0x8427e46826a520b1264B55f31fCB5DDFDc31E349'],
  ['waterfall', '0x517560ec5241836e57eeedd7b7281121957d2878'],
  ['swapper', '0xd0b37dd088896e971ea28446ef3b15bf9b7b4c6d'],
  ['diversifier', '0xaba84a93ae659e37c04088d2a2ae8070818221c5'],
]

// Hovering an address opens a preview of that account. It may read that
// account's head and nothing else.
const POPOVER_BUDGET = 1

const { values: options, positionals } = parseArgs({
  allowPositionals: true,
  options: {
    url: { type: 'string', default: 'http://127.0.0.1:4173' },
    budget: { type: 'string', default: '10' },
    // What a page may load from the store before any click, in KiB.
    kib: { type: 'string', default: '300' },
    seconds: { type: 'string', default: '12' },
    profile: { type: 'string', default: '.work/chrome-profile' },
  },
})

const budget = Number(options.budget)
const byteBudgetKib = Number(options.kib)
const pages =
  positionals.length > 0
    ? positionals.map((entry) => {
        // An address, or address@chainId.
        const [address, chainId] = entry.split('@')
        return ['account', address, chainId && Number(chainId)]
      })
    : DEFAULT_PAGES

const page = await launch(options.profile)
await page.send('Emulation.setDeviceMetricsOverride', {
  width: 1440,
  height: 1200,
  deviceScaleFactor: 1,
  mobile: false,
})
let store = []
let storeBytes = 0
let prefetches = 0
const storeRequests = new Set()
page.on((message) => {
  if (message.method === 'Network.requestWillBeSent') {
    const url = new URL(message.params.request.url)
    if (url.pathname.startsWith('/v1/')) {
      store.push(url.pathname)
      storeRequests.add(message.params.requestId)
    }
    if (/^\/accounts\/[^/]+\/index\.txt$/.test(url.pathname)) prefetches++
  }
  // What came over the wire for a store request: headers and body as sent.
  if (
    message.method === 'Network.loadingFinished' &&
    storeRequests.has(message.params.requestId)
  ) {
    storeBytes += message.params.encodedDataLength
  }
})

// Moves the mouse onto the first link to another account and waits for the
// preview. Returns the address hovered, or undefined if the page has none.
const hoverAnAccountLink = async (ownAddress) => {
  const target = await page.eval(`(() => {
    const own = ${JSON.stringify(ownAddress.toLowerCase())}
    const link = [...document.querySelectorAll('main a[href*="/accounts/0x"]')]
      .find((a) => {
        const box = a.getBoundingClientRect()
        return !a.getAttribute('href').toLowerCase().includes(own) &&
          box.width > 0 && box.top > 0 && box.bottom < window.innerHeight
      })
    if (!link) return null
    const box = link.getBoundingClientRect()
    return { x: box.left + box.width / 2, y: box.top + box.height / 2,
             address: link.getAttribute('href').match(/0x[0-9a-fA-F]{40}/)[0] }
  })()`)
  if (!target) return undefined
  for (const offset of [8, 4, 0]) {
    await page.send('Input.dispatchMouseEvent', {
      type: 'mouseMoved',
      x: target.x - offset,
      y: target.y,
    })
    await page.sleep(80)
  }
  await page.sleep(4000)
  return target.address
}

let failed = false
for (const [label, address, chainId] of pages) {
  store = []
  storeBytes = 0
  prefetches = 0
  await page.goto(
    `${options.url}/accounts/${address}/${chainId ? `?chainId=${chainId}` : ''}`,
  )
  await page.sleep(Number(options.seconds) * 1000)

  const loaded = store.length
  const kib = Math.ceil(storeBytes / 1024)
  const over = loaded > budget || kib > byteBudgetKib
  console.log(
    `${over ? 'OVER' : 'ok  '} ${label} ${address}: ${loaded} store requests (budget ${budget}), ${kib} KiB (budget ${byteBudgetKib}), ${prefetches} link prefetches`,
  )

  store = []
  const hovered = await hoverAnAccountLink(address)
  const overPopover = store.length > POPOVER_BUDGET
  if (hovered) {
    console.log(
      `${overPopover ? 'OVER' : 'ok  '}   hover over ${hovered}: ${store.length} store requests (budget ${POPOVER_BUDGET})`,
    )
  }
  failed ||= over || (hovered !== undefined && overPopover)
}
page.close()
if (failed) {
  console.log('request budget: FAILED')
  process.exitCode = 1
} else {
  console.log('request budget: ok')
}
