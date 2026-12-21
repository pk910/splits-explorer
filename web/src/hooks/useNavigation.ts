import { useCallback } from 'react'

import { useRouter, useSearchParams } from 'next/navigation'

import { getNavigationUri } from '~/utils/devices'

export function useNavigation(): (pathOrUrl: string) => void {
  const router = useRouter()
  const searchParams = useSearchParams()

  const navigate = useCallback(
    (pathOrUrl: string) => {
      router.push(getNavigationUri(searchParams, pathOrUrl))
    },
    [router, searchParams],
  )

  return navigate
}
