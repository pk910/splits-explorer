// Runs GraphQL documents in the browser, against the schema and resolvers of
// the original Splits Explorer server and loaders that read the object
// store. There is no GraphQL server.

import {
  DocumentNode,
  ExecutionResult,
  GraphQLFieldResolver,
  GraphQLResolveInfo,
  GraphQLSchema,
  Kind,
  SelectionSetNode,
  buildSchema,
  execute,
  getNamedType,
  isAbstractType,
  isObjectType,
  parse,
  validate,
} from 'graphql'

import { getApolloServerContext } from '~/gql'
import { CHAIN_ID_TO_NAME } from '~/gql/constants'
import resolvers from '~/gql/resolvers'
import { knownAccountType } from '~/gql/resolvers/loaders/store'
import { getChainAndIdFromKey } from '~/gql/resolvers/loaders/utils'
import { localResolvers } from '~/gql/resolvers/local'
import typeDefs from '~/gql/schema.graphql'

import type { ContextValue } from '~/gql/resolvers/utils'

type Resolver = GraphQLFieldResolver<unknown, ContextValue>
type ResolverMap = { [type: string]: { [field: string]: Resolver } }

// A reference to another account (a recipient, a controller, the account an
// event came from) is answered without reading that account where the query
// asks only what the objects already read can say:
//
// - only the id, as in `controller { id }`: the reference itself has it;
// - id, chain and type, as in `account { id type }`: the type is known if
//   an object read so far carries a copy of it, which the objects of a page
//   do for every address they name;
// - more, but only for some types, as in
//   `account { id ... on Swapper { oracle { id } } }`: the account is read
//   if it is of such a type, and not otherwise. A split's 173 recipients
//   are then not read to find the two that are swappers.
//
// The old server read the account row anyway, which cost it nothing extra
// in a batched SQL query. Here it would be one request per referenced
// account.
//
// The resolver runs as it is, with account loaders that turn the key they
// are asked for into a row made of the id and the known type, or pass it on
// to the real loader.
const LIGHT_FIELDS = ['id', 'chainId', 'type', '__typename']

// The GraphQL type of each account type.
const TYPE_NAME: { [accountType: string]: string } = {
  user: 'User',
  split: 'Split',
  splitV2: 'Split',
  splitV2o1: 'Split',
  splitV2o2: 'Split',
  vesting: 'VestingModule',
  waterfall: 'WaterfallModule',
  liquidSplit: 'LiquidSplit',
  swapper: 'Swapper',
  passThroughWallet: 'PassThroughWallet',
}

// What a selection on an account asks for.
type Wanted = {
  // It asks, for every type, only for fields of LIGHT_FIELDS.
  isLight: boolean
  // It needs to know the account's type: it asks for it, or has parts that
  // apply to some types only.
  needsType: boolean
  // The types for which it asks for more than the light fields, as in
  // `recipient { id ... on Split { recipients { id } } }`.
  fullTypes: Set<string>
}

const wantedOf = (
  info: GraphQLResolveInfo,
  selectionSet: SelectionSetNode | undefined,
  wanted: Wanted = { isLight: true, needsType: false, fullTypes: new Set() },
  typeCondition?: string,
): Wanted => {
  selectionSet?.selections.forEach((selection) => {
    if (selection.kind === Kind.FIELD) {
      const name = selection.name.value
      if (name === 'type' || name === '__typename') wanted.needsType = true
      if (LIGHT_FIELDS.includes(name)) return
      // More than the light fields: for one type, or for all of them.
      if (typeCondition && typeCondition !== 'Account') {
        wanted.fullTypes.add(typeCondition)
      } else {
        wanted.isLight = false
      }
      return
    }
    const fragment =
      selection.kind === Kind.INLINE_FRAGMENT
        ? selection
        : info.fragments[selection.name.value]
    if (!fragment) return
    // A fragment on the Account interface inside one on a concrete type
    // still applies to that type only.
    const own = fragment.typeCondition?.name.value
    const condition = own && own !== 'Account' ? own : typeCondition
    if (condition && condition !== 'Account') wanted.needsType = true
    wantedOf(info, fragment.selectionSet, wanted, condition)
  })
  return wanted
}

const lightLoader = (
  real: { load: (key: string) => Promise<unknown> },
  wanted: Wanted,
) => ({
  load: async (key: string) => {
    const { chainId, id } = getChainAndIdFromKey(key)
    const chain = CHAIN_ID_TO_NAME[chainId]
    const type = knownAccountType(chain, id)
    // Some type is needed for the executor to pick a concrete GraphQL type.
    // Where the type is not asked for, it does not show.
    const stub = (accountType: string) => ({
      id,
      _gsChain: chain,
      _gsGid: '',
      type: accountType,
    })

    if (!wanted.needsType) return stub(type ?? 'user')
    // Nothing read so far says what this address is.
    if (type === undefined) return real.load(key)
    // An address without an account record is no account.
    if (type === null) return undefined
    // The query wants this kind of account in full.
    if (wanted.fullTypes.has(TYPE_NAME[type])) return real.load(key)
    return stub(type)
  },
})

const withLightReferences =
  (resolver: Resolver): Resolver =>
  (parent, args, context, info) => {
    const wanted = info.fieldNodes.reduce(
      (all, node) => wantedOf(info, node.selectionSet, all),
      { isLight: true, needsType: false, fullTypes: new Set<string>() },
    )
    if (!wanted.isLight) return resolver(parent, args, context, info)

    const dataSources = {
      ...context.dataSources,
      accounts: {
        byChainAndIdLoader: lightLoader(
          context.dataSources.accounts.byChainAndIdLoader,
          wanted,
        ),
      },
      splits: {
        byChainAndIdLoader: lightLoader(
          context.dataSources.splits.byChainAndIdLoader,
          wanted,
        ),
      },
    }
    return resolver(
      parent,
      args,
      { ...context, dataSources } as unknown as ContextValue,
      info,
    )
  }

let schema: GraphQLSchema | undefined

// The schema with the resolvers attached, built on first use. This is the
// part of a schema builder such as @graphql-tools/schema that the resolver
// map needs: field resolvers on object types and `__resolveType` on
// interfaces.
const getSchema = (): GraphQLSchema => {
  if (schema) return schema
  const built = buildSchema(typeDefs)
  const accountInterface = built.getType('Account')

  // The original resolvers, and those for the fields this copy adds.
  const all: ResolverMap = {}
  ;[resolvers, localResolvers].forEach((map) =>
    Object.entries(map as unknown as ResolverMap).forEach(([type, fields]) => {
      all[type] = { ...all[type], ...fields }
    }),
  )

  Object.entries(all).forEach(([typeName, fields]) => {
    const type = built.getType(typeName)
    if (!type) throw new Error(`Resolvers for unknown type ${typeName}`)

    Object.entries(fields).forEach(([fieldName, resolver]) => {
      if (fieldName === '__resolveType' && isAbstractType(type)) {
        type.resolveType = resolver as unknown as typeof type.resolveType
      } else if (isObjectType(type) && type.getFields()[fieldName]) {
        const field = type.getFields()[fieldName]
        const target = getNamedType(field.type)
        // Not for the fields of Query: `split(id:) { id }` asks whether the
        // account exists.
        const isAccountReference =
          type !== built.getQueryType() &&
          (target === accountInterface ||
            (isObjectType(target) &&
              target.getInterfaces().includes(accountInterface as never)))
        field.resolve = isAccountReference
          ? withLightReferences(resolver)
          : resolver
      } else {
        throw new Error(`Resolver for unknown field ${typeName}.${fieldName}`)
      }
    })
  })

  schema = built
  return built
}

export type Variables = { [name: string]: unknown }

// The variables as a server would have received them. Callers were written
// for a GraphQL server behind HTTP and pass `{ latestTimestamp: undefined }`
// for "not set"; JSON drops such a key. Handed to the executor as it is, a
// key that is present with the value undefined becomes null, and resolvers
// that test for undefined take it for a value: the activity feed compared
// every event against a null timestamp and returned none.
const asSentOverHttp = (variables?: Variables): Variables | undefined =>
  variables && (JSON.parse(JSON.stringify(variables)) as Variables)

// Executes a document. Every call gets its own loader context, so nothing is
// resolved twice within a request and nothing is carried over to the next;
// what is kept between requests is the store's object cache (~/spx/fetch).
export const run = async (
  document: DocumentNode | string,
  variables?: Variables,
  operationName?: string,
): Promise<ExecutionResult> => {
  let parsed: DocumentNode
  try {
    parsed = typeof document === 'string' ? parse(document) : document
  } catch (error) {
    return { errors: [error as never] }
  }

  const invalid = validate(getSchema(), parsed)
  if (invalid.length > 0) return { errors: invalid }

  return execute({
    schema: getSchema(),
    document: parsed,
    variableValues: asSentOverHttp(variables),
    operationName,
    contextValue: await getApolloServerContext(),
  })
}
