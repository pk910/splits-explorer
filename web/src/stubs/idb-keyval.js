/**
 * Server-side stub for idb-keyval.
 *
 * idb-keyval is a browser-only library that uses indexedDB. When
 * @walletconnect/keyvaluestorage's ESM build is bundled into Next.js server
 * chunks (via @rainbow-me/rainbowkit → walletconnect), its module-level
 * references to idb-keyval cause "indexedDB is not defined" errors at runtime
 * in server functions.
 *
 * This stub replaces idb-keyval on the server so that the WalletConnect
 * storage constructor fails synchronously, triggering its built-in
 * localStorage/memory fallback.
 */

function promisifyRequest() {
  return Promise.resolve()
}

function createStore() {
  return () => Promise.resolve()
}

function get() {
  return Promise.resolve(undefined)
}

function set() {
  return Promise.resolve()
}

function del() {
  return Promise.resolve()
}

function delMany() {
  return Promise.resolve()
}

function clear() {
  return Promise.resolve()
}

function keys() {
  return Promise.resolve([])
}

function values() {
  return Promise.resolve([])
}

function entries() {
  return Promise.resolve([])
}

function getMany() {
  return Promise.resolve([])
}

function setMany() {
  return Promise.resolve()
}

function update() {
  return Promise.resolve()
}

module.exports = {
  promisifyRequest,
  createStore,
  get,
  set,
  del,
  delMany,
  clear,
  keys,
  values,
  entries,
  getMany,
  setMany,
  update,
}
