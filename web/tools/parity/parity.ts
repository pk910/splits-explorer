// Compares this client's GraphQL executor, reading the object store, with
// the original Splits Explorer server, reading the Postgres dump the store
// was imported from. See README.md in this directory.
//
//   node --import ./tools/test-loader.mjs tools/parity/parity.ts [options]
//
//   --server   URL of the original server     (http://127.0.0.1:18080/graphql)
//   --store    URL of the store's v1 prefix   (https://splits-explorer.pk910.de/v1)
//   --per-type accounts sampled per chain and account type (3)
//   --chains   comma-separated chain ids; default: every chain in the store
//   --out      directory for the full report  (.work/parity)
import { DocumentNode, Kind, parse, print, visit } from 'graphql'
import { execFileSync } from 'node:child_process'
import { mkdirSync, readFileSync, readdirSync, writeFileSync } from 'node:fs'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { parseArgs } from 'node:util'

const { values: options } = parseArgs({
  options: {
    server: { type: 'string', default: 'http://127.0.0.1:18080/graphql' },
    store: { type: 'string', default: 'https://splits-explorer.pk910.de/v1' },
    'per-type': { type: 'string', default: '3' },
    chains: { type: 'string' },
    out: { type: 'string', default: '.work/parity' },
    postgres: { type: 'string', default: 'splits-parity-postgres-1' },
  },
})

const web = resolve(dirname(fileURLToPath(import.meta.url)), '../..')
const PER_TYPE = Number(options['per-type'])
const EVENTS_FIRST = 100
const RELATED_LIMIT = 1000

// ---------------------------------------------------------------------------
// The client's documents, read from its source.
// ---------------------------------------------------------------------------

// The documents are `gql` template literals in src/subgraph that include
// each other as ${NAME}. Importing those modules would pull in the whole
// client; reading the literals gives the same text.
const readDocuments = (): { [name: string]: DocumentNode } => {
  const literals = new Map<string, string>()
  const directory = join(web, 'src/subgraph')
  readdirSync(directory)
    .filter((file) => file.endsWith('.ts'))
    .forEach((file) => {
      const source = readFileSync(join(directory, file), 'utf8')
      const pattern = /const (\w+) = gql`([\s\S]*?)`/g
      for (const match of source.matchAll(pattern)) {
        literals.set(match[1], match[2])
      }
    })

  const expand = (name: string): string => {
    const text = literals.get(name)
    if (text === undefined) throw new Error(`No gql literal named ${name}`)
    return text.replace(/\$\{(\w+)\}/g, (_, included) => expand(included))
  }

  const document = (name: string): DocumentNode => {
    const parsed = parse(expand(name))
    // A fragment that is included twice is defined once, as the gql tag
    // does it.
    const seen = new Set<string>()
    return {
      ...parsed,
      definitions: parsed.definitions.filter((definition) => {
        if (definition.kind !== Kind.FRAGMENT_DEFINITION) return true
        if (seen.has(definition.name.value)) return false
        seen.add(definition.name.value)
        return true
      }),
    }
  }

  return {
    account: document('ACCOUNT_QUERY'),
    fullAccount: document('FULL_ACCOUNT_QUERY'),
    accounts: document('ACCOUNTS_QUERY'),
    accountEvents: document('ACCOUNT_EVENTS_QUERY'),
    splitLookup: document('SPLIT_LOOKUP_QUERY'),
    accountLookup: document('ACCOUNT_LOOKUP_QUERY'),
    snapshot: document('SNAPSHOT_QUERY'),
    accountEventsMultichain: document('ACCOUNT_EVENTS_QUERY_V2'),
  }
}

// Fields this client added to the schema. The original server does not know
// them, so they are taken out of what it is asked and out of our answer.
const ADDED_FIELDS = ['recipientsUnknown', 'frozen']

const withoutAddedFields = (document: DocumentNode): DocumentNode =>
  visit(document, {
    Field: (node) =>
      ADDED_FIELDS.includes(node.name.value) ? null : undefined,
  })

// ---------------------------------------------------------------------------
// Samples
// ---------------------------------------------------------------------------

type Json = null | boolean | number | string | Json[] | { [key: string]: Json }
type Sample = { chainId: number; chain: string; id: string; why: string }

const sql = (query: string): string[][] =>
  execFileSync(
    'docker',
    [
      'exec',
      options.postgres,
      'psql',
      '-U',
      'explorer',
      '-d',
      'explorer',
      '-At',
      '-F',
      '|',
      '-c',
      query,
    ],
    { encoding: 'utf8', maxBuffer: 64 * 1024 * 1024 },
  )
    .split('\n')
    .filter((line) => line !== '')
    .map((line) => line.split('|'))

const ZERO = '0x0000000000000000000000000000000000000000'
// An address nobody has: both sides must say that there is nothing.
const UNKNOWN = '0x00000000000000000000000000000000deadbeef'

const samplesOfChain = (chainId: number, chain: string): Sample[] => {
  const samples = new Map<string, Sample>()
  const add = (id: string, why: string) => {
    if (!samples.has(id)) samples.set(id, { chainId, chain, id, why })
  }
  const c = `'${chain}'`

  // A fixed pseudo-random pick per account type.
  sql(
    `select id, type from (
       select id, type, row_number() over (partition by type order by md5(id)) n
       from accounts where _gs_chain = ${c}) t
     where n <= ${PER_TYPE} order by type, n`,
  ).forEach(([id, type]) => add(id, type))

  sql(
    `select account, count(*) from account_events where _gs_chain = ${c}
     group by 1 order by 2 desc limit 2`,
  ).forEach(([id, count]) => add(id, `most events (${count})`))
  sql(
    `select split, count(*) from split_recipients
     where _gs_chain = ${c} and block_range::text like '%,)'
     group by 1 order by 2 desc limit 1`,
  ).forEach(([id, count]) => add(id, `largest split (${count} recipients)`))
  sql(
    `select account, count(*) from split_recipients
     where _gs_chain = ${c} and block_range::text like '%,)'
     group by 1 order by 2 desc limit 2`,
  ).forEach(([id, count]) => add(id, `recipient of most splits (${count})`))
  sql(
    `select account, count(*) from contract_account_earnings where _gs_chain = ${c}
     and length(account) = 42 group by 1 order by 2 desc limit 1`,
  ).forEach(([id, count]) => add(id, `most earnings rows (${count})`))
  sql(
    `select id from splits where _gs_chain = ${c} and parent_entity_type = 'liquidSplit'
     order by md5(id) limit 1`,
  ).forEach(([id]) => add(id, 'split of a liquid split'))
  sql(
    `select id from pass_through_wallets where _gs_chain = ${c}
     and parent_entity_type = 'diversifier' order by md5(id) limit 1`,
  ).forEach(([id]) => add(id, 'diversifier'))

  add(ZERO, 'zero address')
  add(UNKNOWN, 'address without activity')
  return [...samples.values()]
}

// ---------------------------------------------------------------------------
// Running a document on both sides
// ---------------------------------------------------------------------------

type Answer = { data?: Json; errors?: string[] }
type Variables = { [name: string]: unknown }

const askOriginal = async (
  document: DocumentNode,
  variables: Variables,
): Promise<Answer> => {
  const response = await fetch(options.server, {
    method: 'POST',
    headers: { 'content-type': 'application/json' },
    body: JSON.stringify({
      query: print(withoutAddedFields(document)),
      variables,
    }),
  })
  const body = (await response.json()) as {
    data?: Json
    errors?: { message: string }[]
  }
  return { data: body.data, errors: body.errors?.map((e) => e.message) }
}

let runOurs: (
  document: DocumentNode,
  variables: Variables,
) => Promise<{ data?: unknown; errors?: readonly { message: string }[] }>

const askOurs = async (
  document: DocumentNode,
  variables: Variables,
): Promise<Answer> => {
  const result = await runOurs(document, variables)
  return {
    // Through JSON, as the answer of a server would arrive.
    data: JSON.parse(JSON.stringify(result.data ?? null)) as Json,
    errors: result.errors?.map((e) => e.message),
  }
}

// ---------------------------------------------------------------------------
// Comparison
// ---------------------------------------------------------------------------

// Classes of differences that are expected. Everything else is unexplained
// and fails the run.
const CLASS = {
  eventOrder:
    'events of one second in a different order (the original orders by a Goldsky row id the store does not keep)',
  pageBoundary:
    'page of events cut inside one second: the two sides keep different events of that second',
  relatedCut:
    'related-accounts list cut at the limit of 1000: the original returns an arbitrary 1000, the store the newest 1000',
  snapshot:
    'snapshot answers from the chain cursor (block indexed through) instead of the last change of any account',
  idOnly:
    'account referenced by id only: the original answers null when the address has no accounts row, the store answers the id without reading the account',
}

const isObject = (value: Json): value is { [key: string]: Json } =>
  typeof value === 'object' && value !== null && !Array.isArray(value)

// Lists that have an order in the original: events by time, tranches by
// start amount, vesting streams by stream id. All other lists come out of
// SQL without ORDER BY (or ordered by a value that has ties) and are
// compared as sets.
const ORDERED_LISTS = ['accountEvents', 'tranches', 'streams']

const sortKey = (value: Json): string =>
  isObject(value) && typeof value.id === 'string'
    ? value.id
    : JSON.stringify(value)

const normalize = (value: Json, key = ''): Json => {
  if (Array.isArray(value)) {
    const items = value.map((item) => normalize(item))
    return ORDERED_LISTS.includes(key)
      ? items
      : items.sort((a, b) => (sortKey(a) < sortKey(b) ? -1 : 1))
  }
  if (isObject(value)) {
    return Object.fromEntries(
      Object.keys(value)
        .filter((field) => !ADDED_FIELDS.includes(field))
        .sort()
        .map((field) => [field, normalize(value[field], field)]),
    )
  }
  return value
}

type Difference = { path: string; original: Json; ours: Json }

const differences = (
  original: Json,
  ours: Json,
  path = '',
  out: Difference[] = [],
): Difference[] => {
  if (out.length >= 20) return out
  if (Array.isArray(original) && Array.isArray(ours)) {
    if (original.length !== ours.length) {
      out.push({
        path: `${path}.length`,
        original: original.length,
        ours: ours.length,
      })
      return out
    }
    original.forEach((item, i) =>
      differences(item, ours[i], `${path}[${i}]`, out),
    )
  } else if (isObject(original) && isObject(ours)) {
    new Set([...Object.keys(original), ...Object.keys(ours)]).forEach((key) =>
      differences(
        original[key] ?? null,
        ours[key] ?? null,
        `${path}.${key}`,
        out,
      ),
    )
  } else if (JSON.stringify(original) !== JSON.stringify(ours)) {
    out.push({ path, original, ours })
  }
  return out
}

type EventJson = { id: string; timestamp: number; [key: string]: Json }

const sameSet = (a: EventJson[], b: EventJson[]): boolean => {
  const sort = (list: EventJson[]) =>
    JSON.stringify([...list].sort((x, y) => (x.id < y.id ? -1 : 1)))
  return a.length === b.length && sort(a) === sort(b)
}

// Brings two event lists that differ only in an expected way into the same
// form and names the class. `first` is the page size that was asked for.
const reconcileEvents = (
  original: EventJson[],
  ours: EventJson[],
  first: number,
  classes: Set<string>,
): [EventJson[], EventJson[]] => {
  if (JSON.stringify(original) === JSON.stringify(ours)) return [original, ours]

  const byTimeThenId = (list: EventJson[]) =>
    [...list].sort(
      (x, y) => y.timestamp - x.timestamp || (x.id < y.id ? -1 : 1),
    )

  if (sameSet(original, ours)) {
    classes.add(CLASS.eventOrder)
    return [byTimeThenId(original), byTimeThenId(ours)]
  }

  if (original.length === first || ours.length === first) {
    // Leave out the oldest second of either page and see whether the rest
    // agrees.
    const oldest = Math.max(
      original.at(-1)?.timestamp ?? 0,
      ours.at(-1)?.timestamp ?? 0,
    )
    const head = (list: EventJson[]) =>
      list.filter((event) => event.timestamp > oldest)
    if (sameSet(head(original), head(ours))) {
      classes.add(CLASS.pageBoundary)
      if (JSON.stringify(head(original)) !== JSON.stringify(head(ours))) {
        classes.add(CLASS.eventOrder)
      }
      return [byTimeThenId(head(original)), byTimeThenId(head(ours))]
    }
  }
  return [original, ours]
}

const eventLists = (data: Json): [{ [key: string]: Json }, string][] => {
  if (!isObject(data)) return []
  const found: [{ [key: string]: Json }, string][] = []
  if (Array.isArray(data.accountEvents)) found.push([data, 'accountEvents'])
  if (isObject(data.account) && Array.isArray(data.account.accountEvents)) {
    found.push([data.account, 'accountEvents'])
  }
  return found
}

type Outcome = {
  classes: string[]
  unexplained: Difference[]
  // Both sides answered with nothing: no account, no events. Counted, so
  // that a run that agrees on nothing does not look like a pass.
  empty: boolean
}

const isEmptyAnswer = (data: Json): boolean =>
  !isObject(data) ||
  Object.values(data).every(
    (value) =>
      value === null ||
      (Array.isArray(value) && value.every((item) => item === null)) ||
      (isObject(value) &&
        Object.values(value).every(
          (inner) =>
            inner === null || (Array.isArray(inner) && inner.length === 0),
        )),
  )

const compare = (
  name: string,
  original: Answer,
  ours: Answer,
  first: number,
): Outcome => {
  const classes = new Set<string>()

  if (original.errors || ours.errors) {
    const same =
      JSON.stringify(original.errors ?? null) ===
      JSON.stringify(ours.errors ?? null)
    return {
      empty: false,
      classes: [],
      unexplained: same
        ? []
        : [
            {
              path: 'errors',
              original: original.errors ?? null,
              ours: ours.errors ?? null,
            },
          ],
    }
  }

  const a = normalize(original.data ?? null)
  const b = normalize(ours.data ?? null)
  const empty = isEmptyAnswer(a) && isEmptyAnswer(b)

  if (name === 'snapshot') {
    // Different by design; what can be checked is that the store has not
    // indexed less than the dump holds.
    classes.add(CLASS.snapshot)
    const blocks = (data: Json) =>
      new Map(
        (isObject(data) && Array.isArray(data.snapshot) ? data.snapshot : [])
          .filter(isObject)
          .map((row) => [String(row.chainId), Number(row.latestBlock)]),
      )
    const theirs = blocks(a)
    const behind = [...blocks(b)].filter(
      ([chainId, block]) => block < (theirs.get(chainId) ?? 0),
    )
    return {
      empty: false,
      classes: [...classes],
      unexplained: behind.map(([chainId, block]) => ({
        path: `snapshot[${chainId}].latestBlock`,
        original: theirs.get(chainId) ?? null,
        ours: block,
      })),
    }
  }

  const theirLists = eventLists(a)
  eventLists(b).forEach(([holder, key], i) => {
    const theirs = theirLists[i]
    if (!theirs) return
    const [x, y] = reconcileEvents(
      theirs[0][theirs[1]] as EventJson[],
      holder[key] as EventJson[],
      first,
      classes,
    )
    theirs[0][theirs[1]] = x
    holder[key] = y
  })

  if (isObject(a) && isObject(b) && isObject(a.relatedAccounts)) {
    const theirs = a.relatedAccounts
    const mine = isObject(b.relatedAccounts) ? b.relatedAccounts : {}
    Object.keys(theirs).forEach((list) => {
      const x = theirs[list]
      const y = mine[list]
      const isCut =
        (Array.isArray(x) && x.length >= RELATED_LIMIT) ||
        (Array.isArray(y) && y.length >= RELATED_LIMIT)
      if (isCut && JSON.stringify(x) !== JSON.stringify(y)) {
        classes.add(CLASS.relatedCut)
        theirs[list] = null
        mine[list] = null
      }
    })
  }

  const unexplained = differences(a, b).filter(({ original: x, ours: y }) => {
    const isIdOnly = x === null && isObject(y) && Object.keys(y).join() === 'id'
    if (isIdOnly) classes.add(CLASS.idOnly)
    return !isIdOnly
  })

  return { empty, classes: [...classes], unexplained }
}

// ---------------------------------------------------------------------------
// Main
// ---------------------------------------------------------------------------

type Case = {
  name: string
  label: string
  variables: Variables
  first?: number
}

const main = async () => {
  process.env.NEXT_PUBLIC_DATA_URL = options.store
  const { run } = await import('~/gql/execute')
  const { CHAIN_ID_TO_NAME } = await import('~/gql/constants')
  runOurs = run

  const documents = readDocuments()

  const manifest = (await (
    await fetch(`${options.store}/manifest`)
  ).json()) as { chains: { id: number; name: string }[] }
  const wanted = options.chains?.split(',').map(Number)
  const chains = manifest.chains
    .map((chain) => chain.id)
    .filter((id) => CHAIN_ID_TO_NAME[id] !== undefined)
    .filter((id) => !wanted || wanted.includes(id))
  const skipped = manifest.chains.filter(
    (chain) => CHAIN_ID_TO_NAME[chain.id] === undefined,
  )

  const cases: Case[] = [
    { name: 'snapshot', label: 'all chains', variables: {} },
  ]
  const allSamples: Sample[] = []

  chains.forEach((chainId) => {
    const chain = CHAIN_ID_TO_NAME[chainId]
    const samples = samplesOfChain(chainId, chain)
    allSamples.push(...samples)
    const input = (sample: Sample) => ({
      id: sample.id,
      chainId: String(chainId),
    })

    samples.forEach((sample) => {
      const label = `${chain} ${sample.id} (${sample.why})`
      const account = { accountId: sample.id, chainId: String(chainId) }
      cases.push(
        { name: 'account', label, variables: account },
        {
          name: 'fullAccount',
          label,
          variables: { ...account, relatedAccountsLimit: RELATED_LIMIT },
        },
        {
          name: 'accountEvents',
          label,
          variables: { ...account, first: EVENTS_FIRST },
          first: EVENTS_FIRST,
        },
        {
          name: 'splitLookup',
          label,
          variables: { splitId: sample.id, chainId: String(chainId) },
        },
        {
          name: 'accountLookup',
          label,
          variables: {
            accounts: chains.map((id) => ({
              id: sample.id,
              chainId: String(id),
            })),
          },
        },
        {
          name: 'accountEventsMultichain',
          label,
          variables: { accountFilters: [input(sample)], first: 50 },
          first: 50,
        },
      )
    })

    cases.push({
      name: 'accounts',
      label: `${chain}, ${samples.length} sampled accounts in one request`,
      variables: { accounts: samples.map(input) },
    })

    // The activity feed as the wallet dashboard asks for it: several
    // accounts, then with an account type filter, an upstream filter and a
    // chain filter.
    const group = samples.filter((sample) => sample.why !== 'zero address')
    const feed = (label: string, variables: Variables) =>
      cases.push({
        name: 'accountEventsMultichain',
        label: `${chain}, ${label}`,
        variables: { first: 50, ...variables },
        first: 50,
      })
    feed('feed over all sampled accounts', {
      accountFilters: group.map(input),
    })
    feed('feed over all sampled accounts, user events only', {
      accountFilters: group.map(input),
      accountTypeFilters: ['user'],
    })
    feed('feed over all sampled accounts, split and swapper events', {
      accountFilters: group.map(input),
      accountTypeFilters: ['split', 'splitV2', 'swapper'],
    })
    feed('feed with a chain filter that excludes the chain', {
      accountFilters: group.map(input),
      chainIdFilters: [String(chains.find((id) => id !== chainId) ?? 0)],
    })
    const split = samples.find((sample) =>
      sample.why.startsWith('largest split'),
    )
    if (split) {
      feed('feed filtered by an upstream account', {
        accountFilters: group.map(input),
        upstreamAccountFilters: [input(split)],
      })
    }
  })

  console.log(
    `parity: ${cases.length} requests over ${allSamples.length} sampled accounts on ${chains.length} chains`,
  )
  console.log(`  original server: ${options.server}`)
  console.log(`  store:           ${options.store}`)
  if (skipped.length > 0) {
    console.log(
      `  not compared: ${skipped.map((c) => c.name).join(', ')} (the original server does not serve these chains)`,
    )
  }

  type Result = Case & Outcome
  const results: Result[] = []

  const check = async (testCase: Case): Promise<Result> => {
    const document = documents[testCase.name]
    const [original, ours] = await Promise.all([
      askOriginal(document, testCase.variables),
      askOurs(document, testCase.variables),
    ])
    return {
      ...testCase,
      ...compare(testCase.name, original, ours, testCase.first ?? 0),
    }
  }

  // The second page of an activity feed, from where the original's first
  // page ended.
  const secondPage = async (testCase: Case): Promise<Case | undefined> => {
    const answer = await askOriginal(
      documents[testCase.name],
      testCase.variables,
    )
    const events =
      isObject(answer.data ?? null) &&
      Array.isArray((answer.data as { accountEvents?: Json }).accountEvents)
        ? (answer.data as { accountEvents: EventJson[] }).accountEvents
        : []
    const last = events.at(-1)
    if (!last || events.length < (testCase.first ?? 0)) return undefined
    return {
      ...testCase,
      label: `${testCase.label}, second page`,
      variables: {
        ...testCase.variables,
        latestTimestamp: last.timestamp,
        latestLogIndex: last.logIndex,
      },
    }
  }

  const queue = [...cases]
  const worker = async () => {
    for (;;) {
      const testCase = queue.shift()
      if (!testCase) return
      results.push(await check(testCase))
      const isFirstFeedPage =
        testCase.name === 'accountEventsMultichain' &&
        testCase.variables.latestTimestamp === undefined
      if (isFirstFeedPage) {
        const next = await secondPage(testCase)
        if (next) results.push(await check(next))
      }
      if (results.length % 200 === 0) {
        console.log(`  ${results.length} done`)
      }
    }
  }
  await Promise.all(Array.from({ length: 4 }, worker))

  // Report
  const names = Object.keys(documents)
  console.log('')
  console.log(
    'document                   requests  identical  (both empty)  expected differences  unexplained',
  )
  names.forEach((name) => {
    const of = results.filter((result) => result.name === name)
    const bad = of.filter((result) => result.unexplained.length > 0)
    const expected = of.filter(
      (result) => result.unexplained.length === 0 && result.classes.length > 0,
    )
    const identical = of.length - bad.length - expected.length
    const empty = of.filter(
      (result) =>
        result.empty &&
        result.unexplained.length === 0 &&
        result.classes.length === 0,
    )
    const cell = (value: number, width: number) => String(value).padStart(width)
    console.log(
      `${name.padEnd(26)} ${cell(of.length, 8)}  ${cell(identical, 9)}  ${cell(empty.length, 12)}  ${cell(expected.length, 20)}  ${cell(bad.length, 11)}`,
    )
  })

  const classCounts = new Map<string, number>()
  results.forEach((result) =>
    result.classes.forEach((c) =>
      classCounts.set(c, (classCounts.get(c) ?? 0) + 1),
    ),
  )
  console.log('\nexpected differences, by class (requests that show it):')
  if (classCounts.size === 0) console.log('  none')
  classCounts.forEach((count, c) =>
    console.log(`  ${String(count).padStart(5)}  ${c}`),
  )

  const failed = results.filter((result) => result.unexplained.length > 0)
  console.log(`\nunexplained differences: ${failed.length} requests`)
  failed.slice(0, 15).forEach((result) => {
    console.log(`  ${result.name}: ${result.label}`)
    result.unexplained.slice(0, 3).forEach((d) => {
      const short = (value: Json) => JSON.stringify(value)?.slice(0, 110)
      console.log(`    ${d.path}`)
      console.log(`      original: ${short(d.original)}`)
      console.log(`      store:    ${short(d.ours)}`)
    })
  })

  const out = resolve(web, options.out)
  mkdirSync(out, { recursive: true })
  writeFileSync(
    join(out, 'report.json'),
    JSON.stringify({ samples: allSamples, results }, null, 1),
  )
  console.log(`\nfull report: ${join(out, 'report.json')}`)
  console.log(failed.length === 0 ? '\nparity: PASS' : '\nparity: FAIL')
  process.exitCode = failed.length === 0 ? 0 : 1
}

main().catch((error) => {
  console.error(error)
  process.exitCode = 2
})
