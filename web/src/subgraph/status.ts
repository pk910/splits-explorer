// Whether the last GraphQL request in this browser failed to reach the
// server. Pages show one message for it instead of their own empty states.
let isUnreachable = false
const listeners = new Set<() => void>()

export const setGraphqlUnreachable = (value: boolean): void => {
  if (typeof window === 'undefined' || value === isUnreachable) return
  isUnreachable = value
  listeners.forEach((listener) => listener())
}

export const getGraphqlUnreachable = (): boolean => isUnreachable

export const subscribeGraphqlUnreachable = (
  listener: () => void,
): (() => void) => {
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
  }
}
