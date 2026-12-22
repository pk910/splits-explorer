// Keyless public RPC endpoints per chain, in the order they are tried. The
// site has no provider key (a key built into a site is public), so it uses
// what anyone may use, and several of them: a public endpoint limits how
// many requests one visitor may send, and the next one takes over when it
// does (~/utils/transport).
//
// Every endpoint here answers browser requests from any origin (CORS) and
// JSON-RPC batches; checked 2026-12-21 (Hoodi 2026-12-22). Endpoints that limit batches hard
// come last.
export const PUBLIC_RPC_URLS: { [chainId: number]: string[] } = {
  // Ethereum
  1: [
    'https://ethereum-rpc.publicnode.com',
    'https://ethereum.reth.rs/rpc',
    'https://1rpc.io/eth',
  ],
  // Optimism
  10: [
    'https://mainnet.optimism.io',
    'https://optimism-rpc.publicnode.com',
    'https://optimism.drpc.org',
  ],
  // BNB Smart Chain
  56: [
    'https://bsc-rpc.publicnode.com',
    'https://bsc-dataseed.bnbchain.org',
    'https://56.rpc.thirdweb.com',
  ],
  // Gnosis
  100: [
    'https://rpc.gnosischain.com',
    'https://gnosis-rpc.publicnode.com',
    'https://gnosis.drpc.org',
  ],
  // Polygon
  137: ['https://polygon-bor-rpc.publicnode.com', 'https://polygon.drpc.org'],
  // Base
  8453: [
    'https://mainnet.base.org',
    'https://base-rpc.publicnode.com',
    'https://base.drpc.org',
  ],
  // Arbitrum
  42161: [
    'https://arb1.arbitrum.io/rpc',
    'https://arbitrum-one-rpc.publicnode.com',
    'https://arbitrum.drpc.org',
  ],
  // Zora
  7777777: ['https://rpc.zora.energy', 'https://zora.drpc.org'],
  // Sepolia
  11155111: [
    'https://ethereum-sepolia-rpc.publicnode.com',
    'https://11155111.rpc.thirdweb.com',
    'https://sepolia.drpc.org',
  ],
  // Hoodi
  560048: [
    'https://rpc.hoodi.ethpandaops.io',
    'https://ethereum-hoodi-rpc.publicnode.com',
  ],
  // Base Sepolia
  84532: [
    'https://sepolia.base.org',
    'https://base-sepolia-rpc.publicnode.com',
    'https://base-sepolia.drpc.org',
  ],
}
