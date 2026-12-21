import { decodeEventLog } from 'viem'

// eslint-disable-next-line @typescript-eslint/no-explicit-any
function withErrorHandling<T extends any[], R>(
  fn: (...args: T) => R,
): (...args: T) => R | undefined {
  return (...args: T): R | undefined => {
    try {
      return fn(...args)
    } catch {
      return undefined
    }
  }
}

export const safeDecodeEventLog = withErrorHandling(decodeEventLog)
