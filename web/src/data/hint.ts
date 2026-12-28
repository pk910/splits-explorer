// Tells the indexer which tokens a contract was seen to hold, so that it
// can check them itself and name them for the contract for everybody. This
// is the only thing the site ever sends; it goes to the site's own origin.
//
// The answer says nothing, so nothing is shown about it: a report that
// does not get through changes nothing on the page.

import { API_URL } from '~/config'
import { TESTNETS } from '~/constants/chains'

// The most tokens one report may name.
export const HINT_MAX_TOKENS = 50

const HINT_URL = `${API_URL}/hint`

const send = (body: string): Promise<Response> =>
  fetch(HINT_URL, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body,
  })

// Reports the tokens for the contract. Testnets are not reported. Never
// rejects; tries a second time only if the first attempt got no answer or
// the receiver failed.
export const reportTokens = async (
  chainId: number,
  contract: string,
  tokens: string[],
): Promise<void> => {
  if (tokens.length === 0) return
  if (TESTNETS.some((chain) => chain.id === chainId)) return
  const body = JSON.stringify({
    chain: chainId,
    contract,
    tokens: tokens.slice(0, HINT_MAX_TOKENS),
  })
  const hasFailed = async (): Promise<boolean> => {
    try {
      return (await send(body)).status >= 500
    } catch {
      return true
    }
  }
  if (await hasFailed()) await hasFailed()
}
