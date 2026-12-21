const path = require('path')

/** @type {import('next').NextConfig} */
const nextConfig = {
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
  async headers() {
    return [
      {
        source: '/(.*)',
        headers: [
          { key: 'Access-Control-Allow-Origin', value: '*' },
          { key: 'Access-Control-Allow-Methods', value: 'GET,OPTIONS' },
          // Prevents the page from being loaded in an iframe (clickjacking
          // prevention), except by the Safe{Wallet} app.
          {
            key: 'Content-Security-Policy',
            value: `frame-ancestors https://app.safe.global;`,
          },
          // robots.txt allows crawling so search engines can read this header and drop
          // already-listed URLs; a robots.txt disallow would hide it from them.
          { key: 'X-Robots-Tag', value: 'noindex, nofollow' },
        ],
      },
    ]
  },
  async redirects() {
    return [
      {
        source: '/splits/:splitId/',
        destination: '/accounts/:splitId',
        permanent: false,
      },
      {
        source: '/splits/:splitId/edit/',
        destination: '/accounts/:splitId/edit',
        permanent: false,
      },
      {
        source: '/splits/:splitId/transfer/',
        destination: '/accounts/:splitId/transfer',
        permanent: false,
      },
      {
        source: '/splits/',
        destination: '/',
        permanent: false,
      },
      {
        source: '/accounts/',
        destination: '/',
        permanent: false,
      },
      {
        source: '/split/',
        destination: '/new/split',
        permanent: false,
      },
      {
        source: '/waterfall/',
        destination: '/new/waterfall',
        permanent: false,
      },
      {
        source: '/new/recoup/',
        destination: '/new/waterfall',
        permanent: false,
      },
    ]
  },
  sassOptions: {
    includePaths: [path.join(__dirname, 'src')],
    prependData: `@import "styles/variables";`,
  },
  webpack: (config, { isServer }) => {
    // https://github.com/rainbow-me/rainbowkit/blob/main/examples/with-next-app/next.config.js
    // https://github.com/WalletConnect/walletconnect-monorepo/issues/1908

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
