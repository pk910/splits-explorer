import { getSplitMainAddress } from '../../../lib/constants'

import { CHAIN_NAME_TO_ID, WAREHOUSE_ADDRESS } from '../../constants'
import { Account } from '../../db/types/accounts'
import {
  ContractEarningsBalanceGQ,
  ContractEarningsGQ,
  TokenBalance,
} from '../../db/types/balances'
import { BalanceDataSource } from '../loaders/data_source'
import { fetchAccountEvents } from '../loaders/events'
import { getKeyFromChainAndId } from '../loaders/utils'
import { ContextValue } from '../utils'

export const accountResolver = (
  parent: { accountId: string; _gsChain: string },
  _: never,
  contextValue: ContextValue,
) => {
  const accountId = parent.accountId
  const chainId = CHAIN_NAME_TO_ID[parent._gsChain]
  const key = getKeyFromChainAndId(chainId, accountId)

  return contextValue.dataSources.accounts.byChainAndIdLoader.load(key)
}

const balanceResolver = async (
  balanceDataSource: BalanceDataSource,
  parent: Account,
) => {
  const accountId = parent.id
  const chainId = CHAIN_NAME_TO_ID[parent._gsChain]
  const key = getKeyFromChainAndId(chainId, accountId)

  const result = await balanceDataSource.byChainAndAccountLoader.load(key)

  if (!result) return [] // Missing balances should be returned as an array
  return result
}

export const accountContractBalanceResolver = async (
  accountContractBalanceDataSource: BalanceDataSource,
  parent: Account,
  idPrefix: string,
  contractId?: string,
) => {
  const accountId = parent.id
  const chainId = CHAIN_NAME_TO_ID[parent._gsChain]
  const key = getKeyFromChainAndId(chainId, accountId)

  const result =
    await accountContractBalanceDataSource.byChainAndAccountLoader.load(key)

  if (!result) return [] // Missing balances should be returned as an array

  if (contractId) {
    const balances: TokenBalance[] = []
    result.reduce((acc: TokenBalance[], balance) => {
      if (contractId === balance.contract) {
        acc.push({
          _gsGid: balance._gsGid,
          _gsChain: balance._gsChain,
          id: `${idPrefix}-${balance.account}-${balance.token}`,
          account: balance.account,
          amount: balance.amount,
          token: balance.token,
        })
      }
      return acc
    }, balances)
    return balances
  } else {
    const accountContractBalancesMap = new Map<string, TokenBalance>()

    result.map((accountContractBalance) => {
      const id = `${idPrefix}-${accountContractBalance.account}-${accountContractBalance.token}`
      const account = accountContractBalance.account

      const map = accountContractBalancesMap.get(id)
      if (map) {
        map.amount = (
          BigInt(map.amount) + BigInt(accountContractBalance.amount as string)
        ).toString()
      } else {
        const new_map: TokenBalance = {
          id,
          _gsChain: parent._gsChain,
          _gsGid: parent._gsGid,
          account,
          token: accountContractBalance.token,
          amount: accountContractBalance.amount as string,
        }
        accountContractBalancesMap.set(id, new_map)
      }
    })

    return accountContractBalancesMap.values()
  }
}

const contractEarningsResolver = async (
  earningsDataSource: BalanceDataSource,
  parent: Account,
) => {
  const accountId = parent.id
  const chainId = CHAIN_NAME_TO_ID[parent._gsChain]
  const key = getKeyFromChainAndId(chainId, accountId)

  const result = await earningsDataSource.byChainAndAccountLoader.load(key)

  if (!result) return [] // Missing balances should be returned as an array

  const contractAccountToEarningsMap = new Map<string, ContractEarningsGQ>()

  result.map((accountContractEarning) => {
    const id = `ce-${accountContractEarning.contract}-${accountContractEarning.account}`
    const contract = accountContractEarning.contract
    const account = accountContractEarning.account

    const withdrawal: ContractEarningsBalanceGQ = {
      _gsChain: parent._gsChain,
      _gsGid: parent._gsGid,
      id: `w-${id}-${accountContractEarning.token}`,
      contractEarnings: id,
      token: accountContractEarning.token,
      amount: accountContractEarning.amount as string,
    }

    const map = contractAccountToEarningsMap.get(id)
    if (map) {
      map.withdrawals.push(withdrawal)
    } else {
      const new_map: ContractEarningsGQ = {
        id,
        _gsChain: parent._gsChain,
        _gsGid: parent._gsGid,
        contract,
        account,
        withdrawals: [withdrawal],
        internalBalances: [],
      }
      contractAccountToEarningsMap.set(id, new_map)
    }
  })

  return contractAccountToEarningsMap.values()
}

export const baseAccountResolvers = {
  chainId: (parent: Account) => {
    return CHAIN_NAME_TO_ID[parent._gsChain]
  },
  accountEvents: (
    parent: Account,
    args: { first?: number },
  ) => {
    return fetchAccountEvents(parent.id, parent._gsChain, { first: args.first })
  },
  internalBalances: (parent: Account, _: never, contextValue: ContextValue) => {
    return accountContractBalanceResolver(
      contextValue.dataSources.balances.contractBalances,
      parent,
      'ib',
      getSplitMainAddress(CHAIN_NAME_TO_ID[parent._gsChain]).toLowerCase(),
    )
  },
  warehouseBalances: (
    parent: Account,
    _: never,
    contextValue: ContextValue,
  ) => {
    return accountContractBalanceResolver(
      contextValue.dataSources.balances.contractBalances,
      parent,
      'wb',
      WAREHOUSE_ADDRESS.toLowerCase(),
    )
  },
  distributions: (parent: Account, _: never, contextValue: ContextValue) => {
    return balanceResolver(
      contextValue.dataSources.balances.distributions,
      parent,
    )
  },
  contractEarnings: (parent: Account, _: never, contextValue: ContextValue) => {
    return contractEarningsResolver(
      contextValue.dataSources.balances.contractEarnings,
      parent,
    )
  },
  warehouseWithdrawConfig: async (
    parent: Account,
    _: never,
    contextValue: ContextValue,
  ) => {
    const accountId = parent.id
    const chainId = CHAIN_NAME_TO_ID[parent._gsChain]
    const key = getKeyFromChainAndId(chainId, accountId)

    const result =
      await contextValue.dataSources.warehouseWithdrawConfigs.byChainAndAccountLoader.load(
        key,
      )

    if (!result)
      return {
        id: accountId,
        _gsGid: '',
        _gsChain: parent._gsChain,
        account: accountId,
        incentive: '0',
        paused: false,
      }

    return result
  },
}
