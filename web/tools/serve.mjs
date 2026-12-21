// A plain static file server for the exported site (out/), with the rewrite
// rules and redirects the production web server has
// (deploy/apache/splits-explorer-rewrites.conf in the repository root). For checking an export
// locally and for serving a store directory to `next dev`.
//
//   node tools/serve.mjs [--port 4173] [--root out]
//                        [--data <directory of a filesystem store, holding v1/>]
//                        [--data-url https://splits-explorer.pk910.de/v1]
//
// /v1/ is answered from --data if given, otherwise passed on to --data-url.
import { readFile, stat } from 'node:fs/promises'
import { createServer } from 'node:http'
import { extname, join, normalize, resolve } from 'node:path'
import { parseArgs } from 'node:util'

const { values: options } = parseArgs({
  options: {
    port: { type: 'string', default: '4173' },
    root: { type: 'string', default: 'out' },
    data: { type: 'string' },
    'data-url': {
      type: 'string',
      default: 'https://splits-explorer.pk910.de/v1',
    },
  },
})

const root = resolve(options.root)
const dataRoot = options.data && resolve(options.data)
const dataUrl = options['data-url'].replace(/\/$/, '')

const TYPES = {
  '.html': 'text/html; charset=utf-8',
  '.txt': 'text/plain; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.json': 'application/json',
  '.svg': 'image/svg+xml',
  '.png': 'image/png',
  '.ico': 'image/x-icon',
  '.woff2': 'font/woff2',
}

// The redirects that used to be in next.config.js.
const REDIRECTS = [
  [/^\/splits\/([^/]+)\/(edit\/|transfer\/)?$/, '/accounts/$1/$2'],
  [/^\/splits\/$/, '/'],
  [/^\/accounts\/$/, '/'],
  [/^\/split\/$/, '/new/split/'],
  [/^\/waterfall\/$/, '/new/waterfall/'],
  [/^\/new\/recoup\/$/, '/new/waterfall/'],
]

// Every account URL is served by the one page exported for the placeholder
// "_": the HTML document and the payload the client router fetches.
const ACCOUNT = /^\/accounts\/[^/]+\/((?:edit|transfer)\/)?(index\.txt)?$/

const sendFile = async (res, file, status = 200, headers = {}) => {
  const body = await readFile(file)
  res.writeHead(status, {
    'content-type': TYPES[extname(file)] ?? 'application/octet-stream',
    ...headers,
  })
  res.end(body)
}

const inside = (base, path) => {
  const file = join(base, normalize(path))
  return file.startsWith(base) ? file : undefined
}

const serveData = async (req, res, path) => {
  if (dataRoot) {
    // A filesystem store keeps an object under its key, so the head of an
    // account that has sealed chunks is a file next to a directory of the
    // same name; either way the key is the path.
    const file = inside(dataRoot, path)
    try {
      if (!file || !(await stat(file)).isFile()) throw new Error('no object')
      await sendFile(res, file, 200, { 'cache-control': 'no-cache' })
    } catch {
      res.writeHead(404).end()
    }
    return
  }

  const upstream = await fetch(dataUrl + path.slice('/v1'.length))
  res.writeHead(upstream.status, {
    'content-type':
      upstream.headers.get('content-type') ?? 'application/octet-stream',
    'cache-control': upstream.headers.get('cache-control') ?? 'no-cache',
  })
  res.end(Buffer.from(await upstream.arrayBuffer()))
}

createServer(async (req, res) => {
  try {
    if (req.method !== 'GET' && req.method !== 'HEAD') {
      res.writeHead(405).end()
      return
    }
    let path = decodeURIComponent(new URL(req.url, 'http://localhost').pathname)

    if (path.startsWith('/v1/')) {
      await serveData(req, res, path)
      return
    }

    const redirect = REDIRECTS.find(([pattern]) => pattern.test(path))
    if (redirect) {
      res.writeHead(307, { location: path.replace(...redirect) }).end()
      return
    }

    const account = path.match(ACCOUNT)
    if (account) path = `/accounts/_/${account[1] ?? ''}${account[2] ?? ''}`
    if (path.endsWith('/')) path += 'index.html'

    const file = inside(root, path)
    if (file && (await stat(file).catch(() => undefined))?.isDirectory()) {
      res.writeHead(308, { location: `${path}/` }).end()
      return
    }
    try {
      if (!file) throw new Error('outside the root')
      await sendFile(res, file, 200, {
        'cache-control': path.startsWith('/_next/static/')
          ? 'public, max-age=31536000, immutable'
          : 'no-cache',
      })
    } catch {
      await sendFile(res, join(root, '404.html'), 404)
    }
  } catch (error) {
    if (!res.headersSent) res.writeHead(500)
    res.end(String(error))
  }
}).listen(Number(options.port), '127.0.0.1', () => {
  console.log(
    `serving ${root} on http://127.0.0.1:${options.port}, /v1/ from ${dataRoot ?? dataUrl}`,
  )
})
