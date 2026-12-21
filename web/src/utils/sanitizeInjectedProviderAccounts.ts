import { isAddress } from 'viem'

type ProviderListener = (...args: unknown[]) => void

type InjectedProvider = {
  on?: (event: string, listener: ProviderListener) => unknown
  removeListener?: (event: string, listener: ProviderListener) => unknown
}

type WindowWithEthereum = Window & {
  ethereum?: InjectedProvider & { providers?: InjectedProvider[] }
}

const sanitizeAccounts = (accounts: unknown) => {
  if (!Array.isArray(accounts)) return accounts

  return accounts.filter(
    (account): account is string =>
      typeof account === 'string' && isAddress(account),
  )
}

const patchProvider = (provider: InjectedProvider | undefined) => {
  if (!provider?.on) return

  const originalOn = provider.on.bind(provider)
  const originalRemoveListener = provider.removeListener?.bind(provider)
  const accountListeners = new WeakMap<ProviderListener, ProviderListener>()

  provider.on = (event, listener) => {
    if (event !== 'accountsChanged') return originalOn(event, listener)

    const sanitizedListener: ProviderListener = (accounts, ...args) => {
      listener(sanitizeAccounts(accounts), ...args)
    }
    accountListeners.set(listener, sanitizedListener)

    return originalOn(event, sanitizedListener)
  }

  if (originalRemoveListener) {
    provider.removeListener = (event, listener) => {
      const sanitizedListener = accountListeners.get(listener)
      if (event === 'accountsChanged' && sanitizedListener) {
        accountListeners.delete(listener)
        return originalRemoveListener(event, sanitizedListener)
      }

      return originalRemoveListener(event, listener)
    }
  }
}

export const sanitizeInjectedProviderAccounts = () => {
  if (typeof window === 'undefined') return

  const { ethereum } = window as WindowWithEthereum
  if (!ethereum) return
  ;[ethereum, ...(ethereum.providers ?? [])].forEach(patchProvider)
}
