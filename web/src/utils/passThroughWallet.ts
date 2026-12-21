import { mergeWith } from 'lodash'

import { ADDRESS_ZERO } from '~/constants/addresses'
import { ZERO } from '~/constants/splits'
import { IBalance, IPassThroughWallet } from '~/types'

export const isMutable: (arg0: IPassThroughWallet) => boolean = (
  passThroughWallet,
) => passThroughWallet.owner !== ADDRESS_ZERO

export const getPassThroughWalletEarnings: (
  arg0: IPassThroughWallet,
) => IBalance = (passThroughWallet) => {
  const swapOutputs = Object.values(passThroughWallet.swapBalances).map(
    ({ outputs }) => outputs,
  )

  return mergeWith(
    {},
    passThroughWallet.balances,
    passThroughWallet.distributions,
    ...swapOutputs,
    (o: bigint, s: bigint) => (o ?? ZERO) + s,
  )
}
