import { getSplitMainAddress } from '@0xsplits/splits-sdk/constants'
import { uniq, uniqBy } from 'lodash'
import { erc20Abi, MulticallReturnType, PublicClient } from 'viem'

import {
  ADDRESS_ZERO,
  TOKEN_BLACKLIST,
  getSplitsWarehouseAddress,
  isNativeAlias,
} from '~/constants/addresses'
import { SupportedChainId } from '~/constants/chains'
import { MIN_TOKEN_BALANCE, ONE, ZERO } from '~/constants/splits'
import {
  IAccountEvent,
  IAccountEventCsv,
  IAccountType,
  IBalance,
  ILiquidSplit,
  IPassThroughWallet,
  ISplit,
  ISwapper,
  IAddress,
  IVestingModule,
  IAccount,
} from '~/types'
import { getAddress } from '~/utils/addresses'
import { getNumberFromBigNumber } from '~/utils/numbers'
import { getPassThroughWalletEarnings } from '~/utils/passThroughWallet'
import {
  getReadPublicClient,
  isAlchemyPublicClient,
  retryExponentialBackoff,
} from '~/utils/requests'
import { getSplitEarnings, isSplit } from '~/utils/splits'
import { getSwapBalanceTokens, getSwapperEarnings } from '~/utils/swapper'
import { getKnownTokenData, getTokenData, getTokenList } from '~/utils/tokens'
import { getUserBalances, getUserEarnings } from '~/utils/users'
import { getVestingModuleEarnings } from '~/utils/vesting'
import { getWaterfallTotals } from '~/utils/waterfall'

export const getAccountEarnings: (
  arg0: IAccountType | undefined,
) => IBalance = (account) => {
  if (!account) return {}

  if (isSplit(account) || account.type === 'liquidSplit')
    return getSplitEarnings(account)
  if (account.type === 'user') return getUserEarnings(account)
  if (account.type === 'vesting') return getVestingModuleEarnings(account)
  if (account.type === 'swapper') return getSwapperEarnings(account)
  if (account.type === 'passThroughWallet')
    return getPassThroughWalletEarnings(account)
  if (account.type === 'waterfall') {
    return {
      [account.token]: getWaterfallTotals(account).funded,
    }
  }

  throw new Error('Invalid account type')
}

export const getAccountBalances: (arg0: IAccountType) => IBalance = (
  account,
) => {
  if (account.type === 'user') return getUserBalances(account)
  return account.balances
}

export const fetchTransferredErc20s: (
  arg0: string[],
  arg1: SupportedChainId,
) => Promise<{ [key: string]: string[] }> = async (addressList, chainId) => {
  const rpcPublicClient = getReadPublicClient(chainId)

  // Should not be using this for alchemy
  if (isAlchemyPublicClient(rpcPublicClient))
    throw new Error('Dont need to fetch transferred erc20s with Alchemy')

  const tokenList = getTokenList(chainId)
  return addressList.reduce(
    (acc, address) => {
      acc[address] = tokenList.slice()
      return acc
    },
    {} as { [key: string]: string[] },
  )
}

export const setAccountsBalancesMultichain = async (
  accounts: IAccountType[],
) => {
  const accountsByChain: {
    [chainId: number]: IAccountType[]
  } = accounts.reduce(
    (acc, account) => {
      if (!acc[account.chainId]) {
        acc[account.chainId] = []
      }
      acc[account.chainId].push(account)
      return acc
    },
    {} as { [chainId: number]: IAccountType[] },
  )

  const accountsWithTooManyBalances: IAccount[] = []

  await Promise.all(
    Object.entries(accountsByChain).map(async ([chainId, accounts]) => {
      const { accountsWithTooManyTokens: accountsWithTooManyTokensForChain } =
        await setAccountsBalances(
          accounts,
          parseInt(chainId) as SupportedChainId,
        )
      if (accountsWithTooManyTokensForChain.length > 0) {
        accountsWithTooManyBalances.push(...accountsWithTooManyTokensForChain)
      }
    }),
  )

  return { accountsWithTooManyBalances }
}

const setAccountsBalances = async (
  accounts: IAccountType[],
  chainId: SupportedChainId,
) => {
  const rpcPublicClient = getReadPublicClient(chainId)
  const accountsWithTooManyBalances: IAccount[] = []

  // Dont need to fetch erc20 transfers for users
  const addresses = accounts
    .filter((account) => account.type !== 'user')
    .map((account) => account.address)
  const transferredERC20s = isAlchemyPublicClient(rpcPublicClient)
    ? {}
    : await fetchTransferredErc20s(addresses, chainId)
  await Promise.all(
    accounts.map(async (account) => {
      // All balances for user come from subgraph, nothing to fetch
      if (account.type === 'user') return

      // A partial account stands for a contract somebody has a share in.
      // Only the tokens that share has earned before are read, and none of
      // the token list: there can be hundreds of such contracts on a page.
      if (account.isPartial) {
        const tokens = (account.balanceTokens ?? []).map((token) =>
          getAddress(token),
        )
        if (tokens.length === 0) return
        account.balances = await fetchPartialAccountBalances(
          account.address,
          chainId,
          tokens,
        )
        return
      }

      const erc20LookupList = uniq(
        (transferredERC20s[account.address] ?? [])
          .concat(Object.keys(account.splitmainBalances ?? {}))
          // The tokens the store names for the contract; the chain's own
          // currency is read apart from the tokens.
          .concat(account.balanceTokens ?? [])
          // The chain's own currency is read apart from the tokens, under
          // whichever address a list names it.
          .filter((token) => !isNativeAlias(chainId, token))
          .concat(
            isAlchemyPublicClient(rpcPublicClient)
              ? []
              : getLoadedAccountTokensList(account),
          ),
      )
      const { balance, surpassedMaxItems } = await fetchAccountBalance(
        account,
        chainId,
        erc20LookupList.map((token) => getAddress(token)),
      )
      account.balances = balance
      if (surpassedMaxItems) {
        accountsWithTooManyBalances.push(account)
      }
    }),
  )

  return { accountsWithTooManyTokens: accountsWithTooManyBalances }
}

// Due to each alchemy page loading 100 items, this needs to be a multiple of 100
export const MAX_ALCHEMY_BALANCE_FETCH_ITEMS = 300

// The balances of a contract in the given tokens, read on chain in one
// multicall together with those of every other contract asked for in the
// same moment. A split keeps one unit of every ERC-20 back, which is not
// part of what can be distributed.
const fetchPartialAccountBalances = async (
  address: IAddress,
  chainId: SupportedChainId,
  tokens: IAddress[],
): Promise<IBalance> => {
  const publicClient = getReadPublicClient(chainId)
  const results = await publicClient.multicall({
    contracts: getTokenBalanceCalls(tokens, address),
  })
  return tokens.reduce((balances, token, index) => {
    const balance = results[index].result as bigint | undefined
    if (balance === undefined) return balances
    const usable =
      token !== ADDRESS_ZERO && balance > ZERO ? balance - ONE : balance
    if (usable > ZERO) balances[token] = usable
    return balances
  }, {} as IBalance)
}

const fetchAccountBalance: (
  arg0: IAccountType,
  arg1: SupportedChainId,
  arg2: IAddress[],
) => Promise<{ balance: IBalance; surpassedMaxItems: boolean }> = async (
  account,
  chainId,
  erc20LookupList,
) => {
  if (account.type === 'user')
    throw new Error('Should not fetch balance for user, comes from subgraph')
  let balances: IBalance = {}
  let surpassedMaxItems = false

  const rpcPublicClient = getReadPublicClient(chainId)
  if (isAlchemyPublicClient(rpcPublicClient)) {
    const result = await fetchContractBalancesWithAlchemy(
      account.address,
      chainId,
      MAX_ALCHEMY_BALANCE_FETCH_ITEMS,
    )
    balances = result.balances
    surpassedMaxItems = result.surpassedMaxItems
  } else {
    balances = await fetchBalancesWithMulticall(
      account.address,
      chainId,
      erc20LookupList,
    )
  }

  if (isSplit(account)) {
    // Split contracts leave one in the contract for all erc20's. Subtract One from the displayed
    // balance
    Object.keys(balances).map((token) => {
      if (token !== ADDRESS_ZERO) {
        if (balances[token] > ZERO) {
          balances[token] = balances[token] - ONE
        }
      }
    })
  }

  Object.keys(account.splitmainBalances).map((token) => {
    // TODO: is this right? some other check maybe? need this for swapper,
    // need the amounts to be exactly correct.
    if (account.splitmainBalances[token] > ZERO) {
      balances[token] =
        (balances[token] ?? ZERO) + account.splitmainBalances[token]
    }
  })

  Object.keys(account.warehouseBalances).map((token) => {
    // TODO: is this right? some other check maybe? need this for swapper,
    // need the amounts to be exactly correct.
    if (account.warehouseBalances[token] > ZERO) {
      balances[token] =
        (balances[token] ?? ZERO) + account.warehouseBalances[token]
    }
  })

  const filteredBalances = Object.keys(balances).reduce((acc, token) => {
    if (TOKEN_BLACKLIST[chainId]?.includes(token)) return acc

    if (balances[token] !== undefined && balances[token] > ZERO) {
      acc[token] = balances[token]
    }

    return acc
  }, {} as IBalance)

  return {
    balance: filteredBalances,
    surpassedMaxItems,
  }
}

// NOTE: does not include internal balances
export const fetchContractBalancesWithAlchemy = async (
  address: IAddress,
  chainId: SupportedChainId,
  maxItems?: number,
): Promise<{ balances: IBalance; surpassedMaxItems: boolean }> => {
  const rpcPublicClient = getReadPublicClient(chainId)
  if (!isAlchemyPublicClient(rpcPublicClient))
    throw new Error('Cannot call this without an alchemy provider')

  const balances: IBalance = {}
  const getBalanceFunc = rpcPublicClient.getBalance.bind(rpcPublicClient)
  const sendFunc = rpcPublicClient.request.bind(rpcPublicClient)
  let surpassedMaxItems = false

  let fetchedItemsCount = 0

  let pageKey = ''
  // eslint-disable-next-line no-loops/no-loops
  do {
    if (maxItems && fetchedItemsCount >= maxItems) {
      surpassedMaxItems = true
      break
    }

    const promisesArray = [
      retryExponentialBackoff(
        sendFunc,
        [
          {
            method: 'alchemy_getTokenBalances',
            params: [
              address,
              'erc20',
              { pageKey: pageKey ? pageKey : undefined },
            ],
          },
        ] as never,
        // [
        //   'alchemy_getTokenBalances',
        //   [address, 'erc20', { pageKey: pageKey ? pageKey : undefined }],
        // ],
        3,
      ),
    ]
    // Only need to fetch native token on the first loop
    if (!pageKey) {
      promisesArray.push(
        retryExponentialBackoff(getBalanceFunc, [{ address }], 3),
      )
    }

    const results = await Promise.all(promisesArray)

    if (!pageKey) {
      const ethBalance = results[1] as bigint
      balances[ADDRESS_ZERO] = ethBalance
    }

    const erc20Balances = results[0] as {
      tokenBalances: { contractAddress: string; tokenBalance: string }[]
      pageKey: string
    }

    erc20Balances.tokenBalances.forEach(
      (balanceData: { contractAddress: string; tokenBalance: string }) => {
        const formattedAddress = getAddress(balanceData.contractAddress)
        balances[formattedAddress] = BigInt(balanceData.tokenBalance)
      },
    )

    fetchedItemsCount += erc20Balances.tokenBalances.length

    pageKey = erc20Balances.pageKey
  } while (pageKey)

  return { balances, surpassedMaxItems }
}

const fetchBalancesWithMulticall: (
  arg0: IAddress,
  arg1: SupportedChainId,
  arg2: IAddress[],
) => Promise<IBalance> = async (address, chainId, erc20LookupList) => {
  const balances: IBalance = {}

  const erc20Tokens = uniq(erc20LookupList).filter(
    (token) => token !== ADDRESS_ZERO,
  )
  const fullTokenList: IAddress[] = [ADDRESS_ZERO, ...erc20Tokens]

  const publicClient = getReadPublicClient(chainId)

  const contractCalls = getTokenBalanceCalls(fullTokenList, address)

  const [tokenData, multicallResponse] = await Promise.all([
    fetchTokenData(erc20Tokens, chainId),
    publicClient.multicall({
      contracts: contractCalls,
    }),
  ])
  processBalanceMulticallResponse(
    fullTokenList,
    tokenData,
    multicallResponse,
    balances,
  )

  return balances
}

const processBalanceMulticallResponse: (
  arg0: IAddress[],
  arg1: TokenData,
  arg3: MulticallReturnType,
  arg5: IBalance,
) => void = (tokensList, tokenData, multicallResponse, balances) => {
  tokensList.map((token, index) => {
    const data = multicallResponse[index]
    const balance = data.result as bigint
    if (balance === undefined) return

    if (token === ADDRESS_ZERO) {
      balances[ADDRESS_ZERO] = balance
    } else {
      // fetchTokenData leaves out anything without a symbol and decimals
      if (!tokenData[token]) return // ignore non erc20
      balances[token] = balance
    }
  })
}

const getTokenDataCalls = (tokens: IAddress[]) => {
  return tokens
    .map((token) => {
      if (token === ADDRESS_ZERO)
        throw new Error('Cannot fetch data for address zero')

      return [
        {
          address: token,
          abi: erc20Abi,
          functionName: 'symbol',
        },
        {
          address: token,
          abi: erc20Abi,
          functionName: 'decimals',
        },
      ]
    })
    .flat()
}

const ethBalanceAbi = [
  {
    inputs: [{ internalType: 'address', name: 'addr', type: 'address' }],
    name: 'getEthBalance',
    outputs: [{ internalType: 'uint256', name: 'balance', type: 'uint256' }],
    stateMutability: 'view',
    type: 'function',
  },
] as const

const getTokenBalanceCalls = (tokens: IAddress[], address: IAddress) => {
  return tokens.map((token) => {
    if (token === ADDRESS_ZERO)
      return {
        address: '0xcA11bde05977b3631167028862bE2a173976CA11' as IAddress, // multicall3
        abi: ethBalanceAbi,
        functionName: 'getEthBalance',
        args: [address],
      }
    return {
      address: token,
      abi: erc20Abi,
      functionName: 'balanceOf',
      args: [address],
    }
  })
}

type TokenData = {
  [token: string]: {
    symbol: string
    decimals: number
  }
}

// Symbol and decimals of tokens. They come from the app's token list and
// from the token registry of the data store, not from the chain: asking the
// chain for every token of a list is hundreds of calls. Only tokens that
// neither knows are read on chain, in one multicall. A token without symbol
// and decimals is left out.
export const fetchTokenData: (
  arg0: IAddress[],
  arg1: SupportedChainId,
) => Promise<TokenData> = async (tokens, chainId) => {
  const filteredTokens = tokens.filter((token) => token !== ADDRESS_ZERO)

  const tokenData: TokenData = {}
  const known = await Promise.all(
    filteredTokens.map((token) =>
      getKnownTokenData(chainId, token).catch(() => undefined),
    ),
  )
  const unknownTokens = filteredTokens.filter((token, index) => {
    const data = known[index]
    if (data) tokenData[token] = data
    return !data
  })
  if (unknownTokens.length === 0) return tokenData

  const publicClient = getReadPublicClient(chainId)
  const multicallResponse = await publicClient.multicall({
    contracts: getTokenDataCalls(unknownTokens),
  })
  unknownTokens.map((token, index) => {
    const symbol = multicallResponse[index * 2].result as string
    const decimals = multicallResponse[index * 2 + 1].result as number

    if (symbol !== undefined && decimals !== undefined) {
      tokenData[token] = {
        symbol,
        decimals,
      }
    }
  })

  return tokenData
}

// The balances of a wallet: the native token and every token of the app's
// token list it holds, read in one multicall.
export const fetchWalletBalances: (
  arg0: IAddress,
  arg1: SupportedChainId,
) => Promise<IBalance> = async (address, chainId) => {
  const tokens = getTokenList(chainId).map((token) => getAddress(token))
  const balances = await fetchBalancesWithMulticall(address, chainId, tokens)

  return Object.keys(balances).reduce(
    (acc, token) => {
      if (token === ADDRESS_ZERO || balances[token] > ZERO) {
        acc[token] = balances[token]
      }
      return acc
    },
    { [ADDRESS_ZERO]: balances[ADDRESS_ZERO] ?? ZERO } as IBalance,
  )
}

export const getLoadedAccountTokensList: (arg0: IAccountType) => string[] = (
  account,
) => {
  const accountBalances = getAccountBalances(account)
  const balanceTokens = Object.keys(accountBalances).filter(
    (token) => accountBalances[token] > ZERO,
  )

  if (isSplit(account) || account.type === 'liquidSplit') {
    const distributions = Object.keys(account.distributions)
    return uniq(balanceTokens.concat(distributions))
  }

  if (account.type === 'user') {
    const withdrawn = Object.keys(account.withdrawn)
    return uniq(balanceTokens.concat(withdrawn))
  }

  if (account.type === 'vesting') {
    const streamTokens = account.streams?.map((stream) => stream.token) ?? []
    return uniq(balanceTokens.concat(streamTokens))
  }

  if (account.type === 'waterfall') {
    return uniq(balanceTokens.concat([account.token]))
  }

  if (account.type === 'swapper') {
    const swapTokens: string[] = []
    Object.keys(account.swapBalances).map((swapBalanceId) => {
      const [inputToken, outputToken] = getSwapBalanceTokens(swapBalanceId)
      swapTokens.push(inputToken)
      swapTokens.push(outputToken)
    })
    const tokenToBeneficiary = account.tokenToBeneficiary
    return uniq(balanceTokens.concat(swapTokens).concat([tokenToBeneficiary]))
  }

  if (account.type === 'passThroughWallet') {
    const passThroughTokens = Object.keys(account.distributions)
    return uniq(balanceTokens.concat(passThroughTokens))
  }

  throw new Error('Unsupported account type')
}

export const CSV_HEADERS = [
  { key: 'type', label: 'Type' },
  { key: 'timestamp', label: 'Unix Timestamp' },
  { key: 'formattedTimestamp', label: 'Formatted ISO Timestamp' },
  { key: 'transaction', label: 'Transaction ID' },
  { key: 'token', label: 'Token Address' },
  { key: 'tokenSymbol', label: 'Token Symbol' },
  { key: 'amount', label: 'Amount' },
  { key: 'outputToken', label: 'Output Token Address' },
  { key: 'outputTokenSymbol', label: 'Output Token Symbol' },
  { key: 'outputAmount', label: 'Output Amount' },
  { key: 'from', label: 'From Account' },
  { key: 'to', label: 'To Account' },
  { key: 'allocatedTo', label: 'Allocated to Account' },
]

// The rows as lines of the file: every cell in quotes, the cells of a row
// separated by commas.
const csvLine = (cells: unknown[]): string =>
  cells.map((cell) => `"${cell ?? ''}"`).join(',')

export const CSV_HEADER_LINE = csvLine(CSV_HEADERS.map(({ label }) => label))

export const csvLines = (rows: IAccountEventCsv[]): string[] =>
  rows.map((row) =>
    csvLine(
      CSV_HEADERS.map(({ key }) => (row as Record<string, unknown>)[key]),
    ),
  )

export const getCsvFormattedHistory: (
  arg0: SupportedChainId,
  arg1: PublicClient,
  arg2: IAccountEvent[],
) => Promise<IAccountEventCsv[]> = async (
  chainId,
  publicClient,
  accountEvents,
) => {
  return accountEvents.reduce(
    async (acc, accountEvent) => {
      const startingData = {
        type: accountEvent.type,
        timestamp: accountEvent.timestamp,
        // Multiply by 1000 cause it wants milliseconds
        formattedTimestamp: new Date(
          accountEvent.timestamp * 1000,
        ).toISOString(),
        transaction: accountEvent.transaction,
      }

      const newEvents = []

      if (accountEvent.type === 'ReceiveDistributionEvent') {
        const tokenData = await getTokenData(
          chainId,
          accountEvent.token,
          publicClient,
        )
        newEvents.push({
          ...startingData,
          token: accountEvent.token,
          tokenSymbol: tokenData.symbol,
          amount: getNumberFromBigNumber(
            accountEvent.amount,
            tokenData.decimals,
          ),
          from: accountEvent.split,
          to:
            accountEvent.splitType === 'split'
              ? getSplitMainAddress(chainId)
              : getSplitsWarehouseAddress(),
          allocatedTo: accountEvent.account,
        })
      } else if (accountEvent.type === 'DistributeDistributionEvent') {
        const tokenData = await getTokenData(
          chainId,
          accountEvent.token,
          publicClient,
        )
        newEvents.push({
          ...startingData,
          token: accountEvent.token,
          tokenSymbol: tokenData.symbol,
          amount: getNumberFromBigNumber(
            accountEvent.amount,
            tokenData.decimals,
          ),
          from: accountEvent.split,
          to:
            accountEvent.splitType === 'split'
              ? getSplitMainAddress(chainId)
              : getSplitsWarehouseAddress(),
          allocatedTo: accountEvent.account,
        })
      } else if (accountEvent.type === 'DistributionEvent') {
        const tokenData = await getTokenData(
          chainId,
          accountEvent.token,
          publicClient,
        )
        accountEvent.receiveDistributions.map(({ address, amount }) => {
          newEvents.push({
            ...startingData,
            token: accountEvent.token,
            tokenSymbol: tokenData.symbol,
            amount: getNumberFromBigNumber(amount, tokenData.decimals),
            from: accountEvent.account,
            to:
              accountEvent.splitType === 'split'
                ? getSplitMainAddress(chainId)
                : getSplitsWarehouseAddress(),
            allocatedTo: address,
          })
        })
        if (accountEvent.distributeDistribution) {
          newEvents.push({
            ...startingData,
            token: accountEvent.token,
            tokenSymbol: tokenData.symbol,
            amount: getNumberFromBigNumber(
              accountEvent.distributeDistribution.amount,
              tokenData.decimals,
            ),
            from: accountEvent.account,
            to:
              accountEvent.splitType === 'split'
                ? getSplitMainAddress(chainId)
                : getSplitsWarehouseAddress(),
            allocatedTo: accountEvent.distributeDistribution.address,
          })
        }
      } else if (accountEvent.type === 'WithdrawalEvent') {
        const withdrawalData = await Promise.all(
          Object.keys(accountEvent.balances).map(async (token) => {
            const formattedToken = getAddress(token)
            const tokenData = await getTokenData(
              chainId,
              formattedToken,
              publicClient,
            )
            return {
              ...startingData,
              token,
              tokenSymbol: tokenData.symbol,
              amount: getNumberFromBigNumber(
                accountEvent.balances[token],
                tokenData.decimals,
              ),
              from: getSplitMainAddress(chainId),
              to: accountEvent.account,
            }
          }),
        )
        newEvents.push(...withdrawalData)
      } else if (accountEvent.type === 'WarehouseWithdrawEvent') {
        const tokenData = await getTokenData(
          chainId,
          accountEvent.token,
          publicClient,
        )
        newEvents.push({
          ...startingData,
          token: accountEvent.token,
          tokenSymbol: tokenData.symbol,
          amount: getNumberFromBigNumber(
            accountEvent.amount,
            tokenData.decimals,
          ),
          from: getSplitsWarehouseAddress(),
          to: accountEvent.account,
        })
      } else if (accountEvent.type === 'WaterfallFundsEvent') {
        const tokenData = await getTokenData(
          chainId,
          accountEvent.token,
          publicClient,
        )
        accountEvent.receiveDistributions.map(({ address, amount }) => {
          newEvents.push({
            ...startingData,
            token: accountEvent.token,
            tokenSymbol: tokenData.symbol,
            amount: getNumberFromBigNumber(amount, tokenData.decimals),
            from: accountEvent.account,
            to: address,
          })
        })
      } else if (accountEvent.type === 'ReceiveWaterfallFundsEvent') {
        const tokenData = await getTokenData(
          chainId,
          accountEvent.token,
          publicClient,
        )
        newEvents.push({
          ...startingData,
          token: accountEvent.token,
          tokenSymbol: tokenData.symbol,
          amount: getNumberFromBigNumber(
            accountEvent.amount,
            tokenData.decimals,
          ),
          from: accountEvent.waterfallModule,
          to: accountEvent.account,
        })
      } else if (accountEvent.type === 'RecoverNonWaterfallFundsEvent') {
        const tokenData = await getTokenData(
          chainId,
          accountEvent.token,
          publicClient,
        )
        newEvents.push({
          ...startingData,
          token: accountEvent.token,
          tokenSymbol: tokenData.symbol,
          amount: getNumberFromBigNumber(
            accountEvent.amount,
            tokenData.decimals,
          ),
          from: accountEvent.account,
          to: accountEvent.receiver,
        })
      } else if (accountEvent.type === 'ReceiveNonWaterfallFundsEvent') {
        const tokenData = await getTokenData(
          chainId,
          accountEvent.token,
          publicClient,
        )
        newEvents.push({
          ...startingData,
          token: accountEvent.token,
          tokenSymbol: tokenData.symbol,
          amount: getNumberFromBigNumber(
            accountEvent.amount,
            tokenData.decimals,
          ),
          from: accountEvent.waterfallModule,
          to: accountEvent.account,
        })
      } else if (accountEvent.type === 'ReleaseVestingFundsEvent') {
        const releaseData = await Promise.all(
          accountEvent.balancesArray.map(async ({ token, amount }) => {
            const tokenData = await getTokenData(chainId, token, publicClient)
            return {
              ...startingData,
              token,
              tokenSymbol: tokenData.symbol,
              amount: getNumberFromBigNumber(amount, tokenData.decimals),
              from: accountEvent.account,
              to: accountEvent.beneficiary,
            }
          }),
        )
        newEvents.push(...releaseData)
      } else if (accountEvent.type === 'ReceiveVestedFundsEvent') {
        const receiveData = await Promise.all(
          accountEvent.balancesArray.map(async ({ token, amount }) => {
            const tokenData = await getTokenData(chainId, token, publicClient)
            return {
              ...startingData,
              token,
              tokenSymbol: tokenData.symbol,
              amount: getNumberFromBigNumber(amount, tokenData.decimals),
              from: accountEvent.vestingModule,
              to: accountEvent.account,
            }
          }),
        )
        newEvents.push(...receiveData)
      } else if (accountEvent.type === 'SwapFundsEvent') {
        const [inputTokenData, outputTokenData] = await Promise.all([
          getTokenData(chainId, accountEvent.inputToken, publicClient),
          getTokenData(chainId, accountEvent.outputToken, publicClient),
        ])
        newEvents.push({
          ...startingData,
          token: accountEvent.inputToken,
          tokenSymbol: inputTokenData.symbol,
          amount: getNumberFromBigNumber(
            accountEvent.inputAmount,
            inputTokenData.decimals,
          ),
          outputToken: accountEvent.outputToken,
          outputTokenSymbol: outputTokenData.symbol,
          outputAmount: getNumberFromBigNumber(
            accountEvent.outputAmount,
            outputTokenData.decimals,
          ),
          from: accountEvent.account,
          to: accountEvent.recipient,
        })
      } else if (accountEvent.type === 'ReceiveSwappedFundsEvent') {
        const tokenData = await getTokenData(
          chainId,
          accountEvent.token,
          publicClient,
        )
        newEvents.push({
          ...startingData,
          token: accountEvent.token,
          tokenSymbol: tokenData.symbol,
          amount: getNumberFromBigNumber(
            accountEvent.amount,
            tokenData.decimals,
          ),
          from: accountEvent.swapper,
          to: accountEvent.account,
        })
      }

      ;(await acc).push(...newEvents)

      return acc
    },
    Promise.resolve([]) as Promise<IAccountEventCsv[]>,
  )
}

export const checkForBalance: (arg0: IBalance) => boolean = (balance) =>
  Object.values(balance).some((amount) => amount > MIN_TOKEN_BALANCE)

export const validateSplit: (
  arg0: IAccountType | undefined,
) => ISplit | undefined = (account) => {
  if (!account || !isSplit(account)) return
  return account
}

export const validateSwapper: (
  arg0: IAccountType | undefined,
) => ISwapper | undefined = (account) => {
  if (!account || account.type !== 'swapper') return
  return account
}

export const validatePassThroughWallet: (
  arg0: IAccountType | undefined,
) => IPassThroughWallet | undefined = (account) => {
  if (!account || account.type !== 'passThroughWallet') return
  return account
}

export const validateLiquidSplit: (
  arg0: IAccountType | undefined,
) => ILiquidSplit | undefined = (account) => {
  if (!account || account.type !== 'liquidSplit') return
  return account
}

export const validateVesting: (
  arg0: IAccountType | undefined,
) => IVestingModule | undefined = (account) => {
  if (!account || account.type !== 'vesting') return
  return account
}

export const getUpstreamContracts: (arg0: IAccountType) => IAddress[] = (
  account: IAccountType,
) => {
  return [
    ...(account.upstreamLiquidSplits ?? []),
    ...(account.upstreamWaterfalls ?? []),
    ...(account.upstreamSwappers ?? []),
    ...(account.upstreamVesting ?? []),
    ...(account.upstreamPassThroughWallets ?? []),
    ...(account.upstreamSplits ?? []),
  ]
}

export const getControllingContracts: (arg0: IAccountType) => IAddress[] = (
  account: IAccountType,
) => {
  return [
    ...(account.controllingSplits ?? []),
    ...(account.ownedSwappers ?? []),
    ...(account.ownedPassThroughWallets ?? []),
  ]
}

export const dedupAccounts = <T extends IAccount>(accounts: T[]): T[] => {
  return uniqBy(accounts, ({ address, chainId }) =>
    `${address}-${chainId}`.toLowerCase(),
  )
}

export const isAccountPaused = (account: IAccountType): boolean => {
  if (isSplit(account)) return account.distributionsPaused
  if (account.type === 'swapper') return account.paused
  if (account.type === 'passThroughWallet') return account.paused

  return false
}

export const getAccountOwner = (account: IAccountType): string | undefined => {
  if (isSplit(account)) return account.controller
  if (account.type === 'swapper') return account.owner
  if (account.type === 'passThroughWallet') return account.owner
}
