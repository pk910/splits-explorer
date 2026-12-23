// Loads the home page with a wallet connected and reports what the page
// then does: requests per host, JSON-RPC methods, HTTP 429 answers,
// whether the activity feed shows events and whether the Protocol Balance
// box says something. Exits with 1 if one of those is wrong.
//
//   node tools/wallet-check.mjs [--url http://127.0.0.1:4173/] [--seconds 15]
//                               [--idle-after 15]
//                               [--address 0x...] [--block-prices] [--json]
//
// The wallet is a fake EIP-6963 provider injected into the page. It answers
// eth_accounts, eth_requestAccounts and eth_chainId and refuses everything
// else, so nothing can be signed or sent. Needs google-chrome; serve the
// export first (node tools/serve.mjs).
import { parseArgs } from 'node:util'

import { launch } from './lib/cdp.mjs'

const { values: options } = parseArgs({
  options: {
    url: { type: 'string', default: 'http://127.0.0.1:4173/' },
    seconds: { type: 'string', default: '15' },
    // RPC requests begun later than this after the wallet connected count
    // as made while idle: the page has loaded and nobody touches it.
    'idle-after': { type: 'string', default: '15' },
    address: {
      type: 'string',
      default: '0xd054d510F707db6A75659d136E670bC11212f334',
    },
    profile: { type: 'string', default: '.work/chrome-profile' },
    // Makes the price files unreachable, to see the page without prices.
    'block-prices': { type: 'boolean', default: false },
    json: { type: 'boolean', default: false },
  },
})

const WALLET_NAME = 'Check Wallet'

const injectWallet = `(() => {
  const address = ${JSON.stringify(options.address)}
  const provider = {
    isCheckWallet: true,
    request: async ({ method }) => {
      if (method === 'eth_accounts' || method === 'eth_requestAccounts') return [address]
      if (method === 'eth_chainId') return '0x1'
      if (method === 'wallet_getPermissions' || method === 'wallet_requestPermissions') {
        return [{ parentCapability: 'eth_accounts' }]
      }
      const error = new Error('The check wallet only reports its account: ' + method)
      error.code = 4200
      throw error
    },
    on: () => provider,
    removeListener: () => provider,
  }
  const detail = Object.freeze({
    info: {
      uuid: '4b1d7f3c-6f1e-4c53-9a43-2d1f0c9b6a01',
      name: ${JSON.stringify(WALLET_NAME)},
      icon: 'data:image/svg+xml,<svg xmlns="http://www.w3.org/2000/svg" width="32" height="32"><rect width="32" height="32" fill="gray"/></svg>',
      rdns: 'local.check.wallet',
    },
    provider,
  })
  const announce = () =>
    window.dispatchEvent(new CustomEvent('eip6963:announceProvider', { detail }))
  window.addEventListener('eip6963:requestProvider', announce)
  announce()
})()`

const page = await launch(options.profile)
if (options['block-prices']) {
  await page.send('Network.setBlockedURLs', { urls: ['*/v1/*/prices*'] })
}
await page.send('Page.addScriptToEvaluateOnNewDocument', {
  source: injectWallet,
})

const hosts = new Map()
const statuses = new Map()
const methods = new Map()
const rpcHosts = new Set()
const requestHost = new Map()
// Requests for price files of the store.
let priceRequests = 0
const consoleErrors = []
const count = (map, key) => map.set(key, (map.get(key) ?? 0) + 1)

page.on((message) => {
  if (message.method === 'Network.requestWillBeSent') {
    const { request, requestId } = message.params
    const url = new URL(request.url)
    if (url.protocol !== 'http:' && url.protocol !== 'https:') return
    const isStore = url.pathname.startsWith('/v1/')
    const host = isStore ? `${url.host}/v1 (store)` : url.host
    requestHost.set(requestId, host)
    count(hosts, host)
    if (isStore && /\/prices(\/\d+)?$/.test(url.pathname)) priceRequests++

    if (request.method === 'POST' && request.postData?.includes('"jsonrpc"')) {
      rpcHosts.add(host)
      const isIdle =
        connectedAt > 0 &&
        Date.now() > connectedAt + Number(options['idle-after']) * 1000
      if (isIdle) idleRpcRequests++
      try {
        const body = JSON.parse(request.postData)
        ;(Array.isArray(body) ? body : [body]).forEach((call) => {
          // For eth_call, the function selector says what is being read.
          const selector =
            call.method === 'eth_call'
              ? ` ${String(call.params?.[0]?.data ?? '').slice(0, 10)}`
              : ''
          count(methods, `${call.method}${selector}`)
          if (isIdle) count(idleMethods, `${call.method}${selector}`)
        })
        if (Array.isArray(body)) count(methods, '(batched HTTP requests)')
      } catch {
        count(methods, '(unreadable body)')
      }
    }
  }
  if (message.method === 'Network.responseReceived') {
    const host = requestHost.get(message.params.requestId)
    if (host && message.params.response.status === 429) count(statuses, host)
  }
  if (
    message.method === 'Runtime.consoleAPICalled' &&
    message.params.type === 'error'
  ) {
    consoleErrors.push(
      message.params.args
        .map((arg) => arg.value ?? arg.description ?? '')
        .join(' ')
        .slice(0, 300),
    )
  }
  if (message.method === 'Runtime.exceptionThrown') {
    consoleErrors.push(
      message.params.exceptionDetails.exception?.description?.split('\n')[0] ??
        'exception',
    )
  }
})

let connectedAt = 0
let idleRpcRequests = 0
const idleMethods = new Map()

const click = (text, selector = 'button') =>
  page.waitFor(
    `(() => {
       const node = [...document.querySelectorAll(${JSON.stringify(selector)})]
         .find((el) => el.innerText && el.innerText.trim().startsWith(${JSON.stringify(text)}))
       if (!node) return false
       node.click()
       return true
     })()`,
    20000,
  )

let connected = false
let text = ''
let protocolBalance = ''
try {
  await page.goto(options.url)
  // The app connects an announced wallet that already has an account on its
  // own. If it has not after a while, connect through the dialog.
  const short = `${options.address.slice(0, 6)}...${options.address.slice(-4)}`
  const isShown = `document.body.innerText.toLowerCase().includes(${JSON.stringify(short.toLowerCase())})`
  const auto = await page.waitFor(isShown, 8000).catch(() => false)
  if (!auto) {
    await click('Connect Wallet')
    await click(WALLET_NAME, 'button, [role="button"]')
    await page.waitFor(isShown, 15000)
  }
  connected = true
  connectedAt = Date.now()
  await page.sleep(Number(options.seconds) * 1000)
  text = await page.eval(`document.body.innerText.replace(/\\s+/g, ' ')`)
  // What the Protocol Balance box says under its title.
  protocolBalance = await page.eval(`(() => {
    const title = [...document.querySelectorAll('div')]
      .find((el) => el.children.length === 0 && el.innerText.trim() === 'Protocol Balance')
    const box = title?.parentElement
    return box ? box.innerText.replace('Protocol Balance', '').replace(/\\s+/g, ' ').trim() : ''
  })()`)
} catch (error) {
  consoleErrors.push(`check failed: ${error.message}`)
}
page.close()

const sorted = (map) => [...map.entries()].sort((a, b) => b[1] - a[1])
const rpcTotal = sorted(hosts)
  .filter(([host]) => rpcHosts.has(host))
  .reduce((sum, [, n]) => sum + n, 0)
const activity = text.includes('There are no activity events')
  ? 'empty ("There are no activity events")'
  : /Activity/.test(text)
    ? 'shows events'
    : 'activity section not found'

// How the activity list starts, to see what its newest lines are.
const newestActivity = (text.split(/\bActivity\b/)[1] ?? '')
  .trim()
  .slice(0, 260)

// The first line of the box: a USD amount or a number of tokens.
const balanceLine = protocolBalance.split(/ (?=Available|No balances)/)[0]
const isBalanceShown = /\$\s?[\d,.]+|\d+ tokens?/.test(balanceLine)

const report = {
  connected,
  protocolBalance,
  isBalanceShown,
  priceRequests,
  seconds: Number(options.seconds),
  rpcRequests: rpcTotal,
  idleRpcRequests,
  idleRpcMethods: Object.fromEntries(sorted(idleMethods)),
  requestsPerHost: Object.fromEntries(sorted(hosts)),
  answered429: Object.fromEntries(sorted(statuses)),
  rpcMethods: Object.fromEntries(sorted(methods)),
  activity,
  newestActivity,
  consoleErrors: [...new Set(consoleErrors)].slice(0, 10),
}

if (options.json) {
  console.log(JSON.stringify(report, null, 1))
} else {
  console.log(`wallet connected: ${connected}, watched ${options.seconds} s`)
  console.log(`activity feed: ${activity}`)
  console.log(`  newest: ${newestActivity}`)
  console.log(
    `Protocol Balance box: ${isBalanceShown ? 'ok' : 'EMPTY'}: "${protocolBalance}"`,
  )
  console.log(`price requests: ${priceRequests}`)
  console.log(`RPC requests: ${rpcTotal}`)
  console.log(
    `RPC requests later than ${options['idle-after']} s after connecting: ${idleRpcRequests}`,
  )
  sorted(idleMethods).forEach(([method, n]) =>
    console.log(`  ${String(n).padStart(6)}  ${method}`),
  )
  console.log('requests per host:')
  sorted(hosts).forEach(([host, n]) => {
    const limited = statuses.get(host)
    console.log(
      `  ${String(n).padStart(6)}  ${host}${rpcHosts.has(host) ? '  [RPC]' : ''}${limited ? `  (${limited} answered 429)` : ''}`,
    )
  })
  console.log('JSON-RPC calls:')
  sorted(methods)
    .slice(0, 14)
    .forEach(([method, n]) =>
      console.log(`  ${String(n).padStart(6)}  ${method}`),
    )
  console.log('console errors:', report.consoleErrors.length)
  report.consoleErrors.slice(0, 5).forEach((line) => console.log(`  ${line}`))
}

// The checks that must hold with a wallet connected.
const failures = [
  !connected && 'the wallet did not connect',
  !isBalanceShown && 'the Protocol Balance box is empty',
  activity !== 'shows events' && `the activity feed: ${activity}`,
  statuses.size > 0 && 'an endpoint answered 429',
].filter(Boolean)
if (failures.length > 0) {
  console.log(`FAILED: ${failures.join('; ')}`)
  process.exitCode = 1
}
