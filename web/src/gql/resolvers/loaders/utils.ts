import { EventType } from '../../db/types/events'

export const getKeyFromChainAndId = (chainId: number, id: string) => {
  return `${chainId}-${id.toLowerCase()}`
}

export const getChainAndIdFromKey = (key: string) => {
  const index = key.indexOf('-')
  if (index === -1) throw new Error(`Invalid key: ${key}`)

  const chainId = key.slice(0, index)
  const id = key.slice(index + 1)

  return {
    chainId: parseInt(chainId),
    id,
  }
}

export const getKeyFromChainAndEventTypeAndUpstreamEventId = (
  chainId: number,
  eventType: EventType,
  upstreamEventId: string,
) => {
  return `${chainId}-${eventType}-${upstreamEventId.toLowerCase()}`
}

export const getChainAndEventTypeAndUpstreamEventIdFromKey = (key: string) => {
  const { chainId, id: eventTypeAndUpstreamEventId } = getChainAndIdFromKey(key)

  const index = eventTypeAndUpstreamEventId.indexOf('-')
  if (index === -1) throw new Error(`Invalid key: ${key}`)
  const eventType = eventTypeAndUpstreamEventId.slice(0, index) as EventType
  const upstreamEventId = eventTypeAndUpstreamEventId.slice(index + 1)

  return { chainId, eventType, upstreamEventId }
}
