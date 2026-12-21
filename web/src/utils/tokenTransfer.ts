import { Hex, encodeFunctionData, erc20Abi, zeroAddress } from 'viem'

import { Call, IAddress } from '~/types'

const getTokenTransferCall = (
  recipient: IAddress,
  balance: {
    token: IAddress
    amount: bigint
  },
): Call => {
  if (balance.token === zeroAddress) {
    return {
      to: recipient,
      value: balance.amount,
      data: '0x' as Hex,
    }
  }

  return {
    to: balance.token,
    value: 0n,
    data: encodeFunctionData({
      abi: erc20Abi,
      functionName: 'transfer',
      args: [recipient, balance.amount],
    }),
  }
}

export const getTokenTransferCalls = (
  recipient: IAddress,
  balances: {
    token: IAddress
    amount: bigint
  }[],
): Call[] => {
  return balances.map((balance) => getTokenTransferCall(recipient, balance))
}
