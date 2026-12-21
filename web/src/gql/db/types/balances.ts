import { BaseType } from './utils'

export type Token = BaseType & {
  symbol?: string
  decimals?: number
}

export type TokenBalance = BaseType & {
  token: string
  amount: string
  account: string
}

type ContractAccountTokenBalance = TokenBalance & {
  contract: string
}

export type ContractEarningsGQ = BaseType & {
  contract: string
  account: string
  internalBalances: ContractEarningsBalanceGQ[]
  withdrawals: ContractEarningsBalanceGQ[]
}

export type ContractEarningsBalanceGQ = BaseType & {
  contractEarnings: string
  token: string
  amount: string
}

export type DBBalances = {
  tokenDistributions: TokenBalance
  contractAccountWithdrawals: ContractAccountTokenBalance
  contractAccountBalances: ContractAccountTokenBalance
  contractAccountEarnings: ContractAccountTokenBalance
  contractAccountDeposits: ContractAccountTokenBalance
}
