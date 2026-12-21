// Answers the GraphQL requests of the Splits SDK in the page.
//
// The SDK reads contract data over GraphQL for some transactions (v1 and
// liquid split distributions, waterfall and swapper metadata) with a client
// of its own that uses the global `fetch`. Its server URL is set to a path
// nothing serves (LOCAL_GRAPHQL_PATH); requests to it are executed here and
// never leave the browser. Every other request is passed on untouched.

import { LOCAL_GRAPHQL_PATH } from '~/config'
import { run } from '~/gql/execute'

import type { Variables } from '~/gql/execute'

type GraphqlRequest = {
  query?: string
  variables?: Variables
  operationName?: string
}

const json = (body: unknown, status = 200): Response =>
  new Response(JSON.stringify(body), {
    status,
    headers: { 'content-type': 'application/json' },
  })

const localUrl = (input: RequestInfo | URL): URL | undefined => {
  const raw = input instanceof Request ? input.url : String(input)
  // Cheap test first: this runs for every request of the page.
  if (!raw.includes(LOCAL_GRAPHQL_PATH)) return undefined
  const url = new URL(raw, window.location.origin)
  return url.pathname === LOCAL_GRAPHQL_PATH ? url : undefined
}

const readRequest = async (
  url: URL,
  input: RequestInfo | URL,
  init?: RequestInit,
): Promise<GraphqlRequest> => {
  const method = (
    init?.method ?? (input instanceof Request ? input.method : 'GET')
  ).toUpperCase()

  if (method === 'GET') {
    const variables = url.searchParams.get('variables')
    return {
      query: url.searchParams.get('query') ?? undefined,
      variables: variables ? JSON.parse(variables) : undefined,
      operationName: url.searchParams.get('operationName') ?? undefined,
    }
  }

  const body =
    typeof init?.body === 'string'
      ? init.body
      : input instanceof Request
        ? await input.clone().text()
        : ''
  return JSON.parse(body) as GraphqlRequest
}

let isInstalled = false

export const installLocalGraphql = (): void => {
  if (isInstalled || typeof window === 'undefined') return
  isInstalled = true

  const passOn = window.fetch.bind(window)

  window.fetch = async (input, init) => {
    const url = localUrl(input)
    if (!url) return passOn(input, init)

    let request: GraphqlRequest
    try {
      request = await readRequest(url, input, init)
    } catch {
      return json({ errors: [{ message: 'Malformed GraphQL request' }] }, 400)
    }
    if (!request.query) {
      return json(
        { errors: [{ message: 'GraphQL request without a query' }] },
        400,
      )
    }

    return json(
      await run(request.query, request.variables, request.operationName),
    )
  }
}
