import { mergeWith } from 'lodash'

import { ADDRESS_ZERO } from '~/constants/addresses'
import { SupportedChainId } from '~/constants/chains'
import { ONE, TWO, ZERO } from '~/constants/splits'
import {
  IAddress,
  IBalance,
  IDiversifierSwapBalance,
  IPassThroughWallet,
  ISplit,
  ISwapper,
} from '~/types'
import { getSwapperQuoteAmounts } from '~/utils/clientSwapper'
import { getRecipientTokenBalance } from '~/utils/splits'
import {
  getSwapBalanceId,
  getSwapBalanceTokens,
  getSwapBalancesOutputTotal,
} from '~/utils/swapper'

export const getDiversifierEarnings: (
  arg0: IPassThroughWallet,
  arg1: ISplit,
  arg2: ISwapper[],
) => IBalance = (passThroughWallet, split, swappersList) => {
  return mergeWith(
    {},
    getDiversifierSwapBalancesOutputTotal(
      passThroughWallet.balanceQuoteAmounts,
    ),
    getDiversifierDistributed(passThroughWallet, split, swappersList),
    (o, s) => (o ?? ZERO) + s,
  )
}

export const getDiversifierBalances: (
  arg0: IPassThroughWallet,
  arg1: ISplit,
  arg2: ISwapper[],
) => IBalance = (passThroughWallet, split, swappersList) => {
  const allSwapperBalances = swappersList.reduce((acc, swapper) => {
    const swapperBalances = getSwapBalancesOutputTotal(
      swapper.balanceQuoteAmounts,
    )
    return mergeWith(acc, swapperBalances, (o, s) => (o ?? ZERO) + s)
  }, {} as IBalance)

  return mergeWith(
    {},
    passThroughWallet.balances,
    split.balances,
    allSwapperBalances,
    (o, s) => (o ?? ZERO) + s,
  )
}

export const getDiversifierDistributed: (
  arg0: IPassThroughWallet,
  arg1: ISplit,
  arg2: ISwapper[],
) => IBalance = (passThroughWallet, split, swappers) => {
  const tokens = getDiversifierSwappedInputTokens(passThroughWallet, split)

  return tokens.reduce((acc, inputToken) => {
    const outputs = getDiversifierSwappedTokenTotalOutput(
      inputToken,
      passThroughWallet,
      split,
      swappers,
    )
    Object.keys(outputs).map((outputToken) => {
      acc[outputToken] = (acc[outputToken] ?? ZERO) + outputs[outputToken]
    })
    return acc
  }, {} as IBalance)
}

export const getDiversifierQuoteAmounts: (
  arg0: SupportedChainId,
  arg1: IBalance,
  arg2: ISplit,
  arg3: ISwapper[],
) => Promise<IDiversifierSwapBalance> = async (
  chainId,
  passThroughWalletBalances,
  split,
  swappers,
) => {
  const swapperAddresses = swappers.map((swapper) => swapper.address)
  const nonSwapperRecipientAddresses = split.recipients
    .map((recipient) => recipient.address)
    .filter((address) => !swapperAddresses.includes(address))

  // Combine calculated split balance for each recipient with each swapper's balance
  const balancesWaitingForSplit = mergeWith(
    {},
    passThroughWalletBalances,
    split.balances,
    (o, s) => (o ?? ZERO) + s,
  )
  const combinedBalancesPerRecipient: { [address: string]: IBalance } = {}
  swappers.map((swapper) => {
    const combinedBalances = mergeWith({}, swapper.balances)
    Object.keys(balancesWaitingForSplit).map((token) => {
      const pendingBalance = getRecipientTokenBalance(
        swapper.address,
        split,
        balancesWaitingForSplit[token],
      )

      combinedBalances[token] =
        (combinedBalances[token] ?? ZERO) + pendingBalance

      // Need to subtract one from this balance if the split's distributions amount
      // for this token is 0 (two if erc20). That (likely) means one of the token
      // will be kept in the split / splitmain after the distribution/withdrawal
      // and before the swap.
      if (!split.distributions[token] || split.distributions[token] <= ZERO) {
        let subAmount = ONE
        if (token !== ADDRESS_ZERO) subAmount = TWO
        combinedBalances[token] = combinedBalances[token] - subAmount
      }
    })
    combinedBalancesPerRecipient[swapper.address] = combinedBalances
  })
  nonSwapperRecipientAddresses.map((nonSwapperRecipientAddress) => {
    const combinedBalances: IBalance = {}
    Object.keys(balancesWaitingForSplit).map((token) => {
      const pendingBalance = getRecipientTokenBalance(
        nonSwapperRecipientAddress,
        split,
        balancesWaitingForSplit[token],
      )
      combinedBalances[token] =
        (combinedBalances[token] ?? ZERO) + pendingBalance
    })
    combinedBalancesPerRecipient[nonSwapperRecipientAddress] = combinedBalances
  })

  const diversifierSwapBalances: IDiversifierSwapBalance = {}
  await Promise.all(
    Object.keys(combinedBalancesPerRecipient).map(async (accountAddress) => {
      if (swapperAddresses.includes(accountAddress as IAddress)) {
        const swapper = swappers.filter(
          (swapper) => swapper.address === accountAddress,
        )[0]
        const quoteAmounts = await getSwapperQuoteAmounts(
          chainId,
          swapper,
          combinedBalancesPerRecipient[accountAddress],
        )

        Object.keys(quoteAmounts).map((swapBalanceId) => {
          const [inputToken, outputToken] = getSwapBalanceTokens(swapBalanceId)
          updateDiversifierSwapBalance(
            diversifierSwapBalances,
            accountAddress,
            inputToken,
            quoteAmounts[swapBalanceId].inputAmount,
            outputToken,
            quoteAmounts[swapBalanceId].outputAmount,
          )
        })
      } else {
        Object.keys(combinedBalancesPerRecipient[accountAddress]).map(
          (token) => {
            updateDiversifierSwapBalance(
              diversifierSwapBalances,
              accountAddress,
              token,
              combinedBalancesPerRecipient[accountAddress][token],
              token,
              combinedBalancesPerRecipient[accountAddress][token],
            )
          },
        )
      }
    }),
  )

  return diversifierSwapBalances
}

const updateDiversifierSwapBalance: (
  arg0: IDiversifierSwapBalance,
  arg1: string,
  arg2: string,
  arg3: bigint,
  arg4: string,
  arg5: bigint,
) => void = (
  diversifierSwapBalances,
  recipientAddress,
  inputToken,
  inputAmount,
  outputToken,
  outputAmount,
) => {
  diversifierSwapBalances[inputToken] =
    diversifierSwapBalances[inputToken] ?? {}
  diversifierSwapBalances[inputToken][recipientAddress] =
    diversifierSwapBalances[inputToken][recipientAddress] ?? {
      inputAmount: ZERO,
      outputToken,
      outputAmount: ZERO,
    }

  const balancesToUpdate = diversifierSwapBalances[inputToken][recipientAddress]
  balancesToUpdate.inputAmount = balancesToUpdate.inputAmount + inputAmount
  balancesToUpdate.outputAmount = balancesToUpdate.outputAmount + outputAmount
}

export const getDiversifierSwapBalancesOutputTotal: (
  arg0: IDiversifierSwapBalance,
) => IBalance = (swapBalances) => {
  const output: IBalance = {}
  Object.keys(swapBalances).map((inputToken) => {
    Object.keys(swapBalances[inputToken]).map((recipientAddress) => {
      output[swapBalances[inputToken][recipientAddress].outputToken] =
        (output[swapBalances[inputToken][recipientAddress].outputToken] ??
          ZERO) + swapBalances[inputToken][recipientAddress].outputAmount
    })
  })

  return output
}

export const getDiversifierTokenTotalInput: (
  arg0: IPassThroughWallet,
  arg1: string,
) => bigint = (passThroughWallet, inputToken) => {
  return Object.keys(passThroughWallet.balanceQuoteAmounts[inputToken]).reduce(
    (acc, recipientAddress) => {
      const recipientBalances =
        passThroughWallet.balanceQuoteAmounts[inputToken][recipientAddress]
      return acc + recipientBalances.inputAmount
    },
    ZERO,
  )
}

export const getDiversifierTokenTotalOutput: (
  arg0: IPassThroughWallet,
  arg1: string,
) => IBalance = (passThroughWallet, inputToken) => {
  return Object.keys(passThroughWallet.balanceQuoteAmounts[inputToken]).reduce(
    (acc, recipientAddress) => {
      const recipientBalances =
        passThroughWallet.balanceQuoteAmounts[inputToken][recipientAddress]
      acc[recipientBalances.outputToken] =
        (acc[recipientBalances.outputToken] ?? ZERO) +
        recipientBalances.outputAmount
      return acc
    },
    {} as IBalance,
  )
}

export const getDiversifierSwappedInputTokens: (
  arg0: IPassThroughWallet,
  arg1: ISplit,
) => string[] = (passThroughWallet, split) => {
  return Array.from(
    new Set(
      Object.keys(passThroughWallet.swapBalances).concat(
        Object.keys(split.distributions),
      ),
    ),
  )
}

export const getDiversifierSwappedTokenTotalInput: (
  arg0: string,
  arg1: IPassThroughWallet,
  arg2: ISplit,
) => bigint = (inputToken, passThroughWallet, split) => {
  const directOwnerTradeAmount =
    passThroughWallet.swapBalances[inputToken]?.inputAmount ?? ZERO
  const splitAmount = split.distributions[inputToken] ?? ZERO

  return directOwnerTradeAmount + splitAmount
}

export const getDiversifierSwappedTokenTotalOutput: (
  arg0: string,
  arg1: IPassThroughWallet,
  arg2: ISplit,
  arg3: ISwapper[],
) => IBalance = (inputToken, passThroughWallet, split, swappers) => {
  const [swappedInputAmounts, swappedOutputAmounts] = swappers.reduce(
    (acc, swapper) => {
      const swapBalanceId = getSwapBalanceId(
        inputToken,
        swapper.tokenToBeneficiary,
      )

      if (swapper.swapBalances[swapBalanceId]) {
        acc[0][inputToken] =
          (acc[0][inputToken] ?? ZERO) +
          swapper.swapBalances[swapBalanceId].inputAmount
        acc[1][swapper.tokenToBeneficiary] =
          (acc[1][swapper.tokenToBeneficiary] ?? ZERO) +
          swapper.swapBalances[swapBalanceId].outputAmount
      }

      return acc
    },
    [{} as IBalance, {} as IBalance],
  )

  const userAmount = split.distributions[inputToken]
    ? split.distributions[inputToken] -
      (swappedInputAmounts[inputToken] ?? ZERO)
    : ZERO

  if (userAmount > ZERO)
    swappedOutputAmounts[inputToken] =
      (swappedOutputAmounts[inputToken] ?? ZERO) + userAmount

  // Add direct swap balances on the pass through wallet (from owner trades through exec calls)
  const directOutputs =
    passThroughWallet.swapBalances[inputToken]?.outputs ?? {}
  Object.keys(directOutputs).map((outputToken) => {
    swappedOutputAmounts[outputToken] =
      (swappedOutputAmounts[outputToken] ?? ZERO) + directOutputs[outputToken]
  })

  return swappedOutputAmounts
}
