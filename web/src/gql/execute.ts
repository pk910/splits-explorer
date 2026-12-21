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
import { getChainAndIdFromKey } from '~/gql/resolvers/loaders/utils'
import typeDefs from '~/gql/schema.graphql'

import type { ContextValue } from '~/gql/resolvers/utils'

type Resolver = GraphQLFieldResolver<unknown, ContextValue>
type ResolverMap = { [type: string]: { [field: string]: Resolver } }

// A reference to an account of which a query wants nothing but the id, such
// as `controller { id }` or `contractEarnings { contract { id } }`, is
// answered from the reference itself. The old server read the account row
// anyway, which cost it nothing extra in a batched SQL query; here it would
// be one request per referenced account, and an address can have earnings
// in thousands of contracts.
//
// The resolver runs as it is, with account loaders that turn the key they
// are asked for into a row holding the id. (The row needs some account type
// for the executor to pick a concrete GraphQL type; with only `id` selected
// the choice does not show.)
const idOnlyLoader = {
  load: async (key: string) => {
    const { chainId, id } = getChainAndIdFromKey(key)
    return { id, _gsChain: CHAIN_ID_TO_NAME[chainId], _gsGid: '', type: 'user' }
  },
}

const wantsOnlyId = (info: GraphQLResolveInfo): boolean =>
  info.fieldNodes.every((node) =>
    node.selectionSet?.selections.every(
      (selection) =>
        selection.kind === Kind.FIELD && selection.name.value === 'id',
    ),
  )

const withIdShortcut =
  (resolver: Resolver): Resolver =>
  (parent, args, context, info) => {
    if (!wantsOnlyId(info)) return resolver(parent, args, context, info)
    const dataSources = {
      ...context.dataSources,
      accounts: { byChainAndIdLoader: idOnlyLoader },
      splits: { byChainAndIdLoader: idOnlyLoader },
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

  Object.entries(resolvers as unknown as ResolverMap).forEach(
    ([typeName, fields]) => {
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
            ? withIdShortcut(resolver)
            : resolver
        } else {
          throw new Error(`Resolver for unknown field ${typeName}.${fieldName}`)
        }
      })
    },
  )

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
