const path = require('path')

const isDev = process.env.NODE_ENV === 'development'

// Where `next dev` gets the indexed data from. A directory written by
// `splits-indexer` with the filesystem store can be served with
// `node tools/serve.mjs --data <dir>` and named here.
const DEV_DATA_URL = (
  process.env.DEV_DATA_URL || 'https://splits-explorer.pk910.de/v1'
).replace(/\/$/, '')

/** @type {import('next').NextConfig} */
const nextConfig = {
  // The site is exported as static files (out/). Response headers, redirects
  // and the rewrite for /accounts/<address>/ are the web server's job:
  // deploy/apache/splits-explorer-rewrites.conf in the repository root.
  output: isDev ? undefined : 'export',
  trailingSlash: true,
  experimental: {
    // Not enabled automatically because we have a custom webpack config.
    // Runs the client/server/edge compilations in worker processes that
    // release their memory on exit, instead of accumulating it in the main
    // build process.
    webpackBuildWorker: true,
    // Trades a little build speed for a lower peak memory footprint.
    webpackMemoryOptimizations: true,
  },
  images: {
    // No image optimizer without a server.
    unoptimized: true,
    remotePatterns: [
      {
        protocol: 'https',
        hostname: '**',
      },
    ],
  },
  onDemandEntries: {
    // period (in ms) where the server will keep pages in the buffer
    maxInactiveAge: 120 * 1000,
    // number of pages that should be kept simultaneously without being disposed
    pagesBufferLength: 3,
  },
  // Development only: the export has no server. /v1/ is the object store
  // (in production the same origin serves it), and every account URL renders
  // the one page that was built for the placeholder, as the web server's
  // rewrite rules do in production.
  ...(isDev && {
    async rewrites() {
      return [
        { source: '/v1/:path*', destination: `${DEV_DATA_URL}/:path*` },
        { source: '/accounts/:account/', destination: '/accounts/_/' },
        {
          source: '/accounts/:account/:page(edit|transfer)/',
          destination: '/accounts/_/:page/',
        },
      ]
    },
  }),
  sassOptions: {
    includePaths: [path.join(__dirname, 'src')],
    prependData: `@import "styles/variables";`,
  },
  webpack: (config, { isServer }) => {
    // https://github.com/rainbow-me/rainbowkit/blob/main/examples/with-next-app/next.config.js
    // https://github.com/WalletConnect/walletconnect-monorepo/issues/1908

    // The GraphQL schema is bundled as text (src/gql/execute.ts).
    config.module.rules.push({ test: /\.graphql$/, type: 'asset/source' })

    config.resolve.fallback = { fs: false, net: false, tls: false }
    config.externals.push('pino-pretty', 'lokijs', 'encoding')

    if (isServer) {
      // Prevent indexedDB errors in server functions.
      // @walletconnect/keyvaluestorage's ESM build uses idb-keyval which
      // accesses indexedDB. This leaks into server chunks via:
      //   useConnectModal (rainbowkit) → walletconnect → idb-keyval → indexedDB
      // Stubbing idb-keyval on the server lets WalletConnect's built-in
      // try/catch fall back to localStorage/memory storage instead.
      config.resolve.alias = {
        ...config.resolve.alias,
        'idb-keyval': path.resolve(__dirname, 'src/stubs/idb-keyval.js'),
      }
    }

    return config
  },
}

module.exports = nextConfig
