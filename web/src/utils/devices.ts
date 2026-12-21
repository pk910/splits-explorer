import { ReadonlyURLSearchParams } from 'next/navigation'

import { isSupportedChainId } from '~/utils'

export const isMobileDevice = (): boolean => {
  if (typeof window !== 'undefined')
    return /Android|webOS|iPhone|iPad|iPod|BlackBerry|IEMobile|Opera Mini/i.test(
      navigator.userAgent,
    )

  return false
}

export const getNavigationUri: (
  arg0: ReadonlyURLSearchParams | null,
  arg1: string,
) => string = (searchParams, uri) => {
  const chainIdParam = searchParams?.get('chainId')
  return getNavigationUriParam(
    Array.isArray(chainIdParam) ? chainIdParam[0] : chainIdParam,
    uri,
  )
}

export const getNavigationUriParam: (
  arg0: string | null | undefined,
  arg1: string,
) => string = (chainIdParam, uri) => {
  if (uri.includes('chainId=')) return uri

  let chainId
  if (chainIdParam && typeof chainIdParam === 'string') {
    try {
      chainId = parseInt(chainIdParam)
    } catch {
      // Invalid integer
      chainId = undefined
    }
  }

  return chainId && isSupportedChainId(chainId)
    ? updateQueryStringParameter(uri, 'chainId', chainId.toString())
    : uri
}

export function updateQueryStringParameter(
  uri: string,
  key: string,
  value: string,
) {
  const re = new RegExp('([?&])' + key + '=.*?(&|$)', 'i')
  const separator = uri.indexOf('?') !== -1 ? '&' : '?'
  if (uri.match(re)) {
    return uri.replace(re, '$1' + key + '=' + value + '$2')
  } else {
    return uri + separator + key + '=' + value
  }
}
