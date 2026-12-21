import { UserRejectedRequestError } from 'viem'

type JsonRpcError = {
  code?: number
  message?: string
  stack?: string
  data?: {
    code?: number
    message?: string
  }
}

const ERROR_SNIPPETS_TO_IGNORE = [
  'user denied transaction signature',
  'user rejected the transaction',
  'user rejected the request',
]

const shouldFilterError = (err: Error | JsonRpcError) => {
  return ERROR_SNIPPETS_TO_IGNORE.some((snippet) =>
    err.message?.toLowerCase().includes(snippet),
  )
}

// Logs unexpected errors to the browser console. Wallet rejections are
// expected and skipped. Hook an error reporter in here if you run one.
export const captureException = (err: unknown): void => {
  if (err instanceof UserRejectedRequestError) return
  if (
    (err instanceof Error || (typeof err === 'object' && err !== null)) &&
    shouldFilterError(err as JsonRpcError)
  )
    return

  // eslint-disable-next-line no-console
  console.error(err)
}
