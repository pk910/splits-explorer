import { gql } from '@urql/core'

import { SupportedChainId } from '~/constants/chains'
import {
  ACCOUNT_FIELDS_FRAGMENT,
  RECIPIENT_FIELDS_FRAGMENT,
  SPLIT_FIELDS_FRAGMENT,
} from '~/subgraph/split'
import { SWAPPER_FIELDS_FRAGMENT } from '~/subgraph/swapper'
import {
  formatGqlContractEarnings,
  formatBalances,
  formatTokenBalances,
} from '~/subgraph/token'
import {
  IBalance,
  IPassThroughWallet,
  IPassThroughWalletSwapBalance,
} from '~/types'
import {
  GqlPassThroughWallet,
  GqlPassThroughWalletSwapBalance,
} from '~/types/gqlTypes'
import { getAddress } from '~/utils/addresses'

const PASS_THROUGH_WALLET_SWAP_BALANCE_FRAGMENT = gql`
  fragment PassThroughWalletSwapBalanceFragment on PassThroughWalletSwapBalance {
    inputToken {
      id
    }
    inputAmount
    outputs {
      token {
        id
      }
      amount
    }
  }
`

// A pass-through wallet by itself: where it passes funds on to is named,
// not loaded. For the preview shown on hovering an address.
export const PASS_THROUGH_WALLET_PREVIEW_FIELDS_FRAGMENT = gql`
  fragment PassThroughWalletPreviewFieldsFragment on PassThroughWallet {
    owner {
      id
    }
    paused
    passThroughAccount {
      id
    }
    passThroughSwapBalances: swapBalances {
      ...PassThroughWalletSwapBalanceFragment
    }
  }

  ${PASS_THROUGH_WALLET_SWAP_BALANCE_FRAGMENT}
`
export const PASS_THROUGH_WALLET_FIELDS_FRAGMENT = gql`
  fragment PassThroughWalletFieldsFragment on PassThroughWallet {
    owner {
      id
    }
    paused
    passThroughAccount {
      id
      ... on Split {
        ...AccountFieldsFragment
        ...SplitFieldsFragment
        recipients {
          ...RecipientFieldsFragment
          account {
            id
            ... on Swapper {
              ...AccountFieldsFragment
              ...SwapperFieldsFragment
            }
          }
        }
      }
    }
    passThroughSwapBalances: swapBalances {
      ...PassThroughWalletSwapBalanceFragment
    }
  }

  ${ACCOUNT_FIELDS_FRAGMENT}
  ${SPLIT_FIELDS_FRAGMENT}
  ${RECIPIENT_FIELDS_FRAGMENT}
  ${SWAPPER_FIELDS_FRAGMENT}
  ${PASS_THROUGH_WALLET_SWAP_BALANCE_FRAGMENT}
`

const formatPassThroughWalletSwapBalances: (
  arg0: GqlPassThroughWalletSwapBalance[],
) => IPassThroughWalletSwapBalance = (gqlPassThroughWaleltSwapBalances) => {
  return gqlPassThroughWaleltSwapBalances.reduce(
    (acc, passThroughWalletSwapBalance) => {
      const inputToken = getAddress(passThroughWalletSwapBalance.inputToken.id)
      const inputAmount = BigInt(passThroughWalletSwapBalance.inputAmount)
      const outputs = passThroughWalletSwapBalance.outputs.reduce(
        (outputAcc, passThroughWalletSwapBalanceOutput) => {
          const token = getAddress(passThroughWalletSwapBalanceOutput.token.id)
          const amount = BigInt(passThroughWalletSwapBalanceOutput.amount)
          outputAcc[token] = amount
          return outputAcc
        },
        {} as IBalance,
      )

      acc[inputToken] = {
        inputAmount,
        outputs,
      }

      return acc
    },
    {} as IPassThroughWalletSwapBalance,
  )
}

export const formatGqlPassThroughWallet: (
  arg0: GqlPassThroughWallet,
) => IPassThroughWallet = (gqlPassThroughWallet) => {
  // One mainnet pass-through wallet is flagged as a diversifier by the indexer
  // but isn't one; show it as a plain pass-through wallet.
  const isMisflaggedDiversifier =
    getAddress(gqlPassThroughWallet.id) ===
      '0x50B6A164ca5673BC6c5bF5E6D9F31587180bf8E7' &&
    parseInt(gqlPassThroughWallet.chainId) === 1
  const parentEntityType = isMisflaggedDiversifier
    ? undefined
    : gqlPassThroughWallet.parentEntityType

  return {
    type: 'passThroughWallet',
    chainId: parseInt(gqlPassThroughWallet.chainId) as SupportedChainId,
    distributions: formatTokenBalances(gqlPassThroughWallet.distributions),
    address: getAddress(gqlPassThroughWallet.id),
    balances: {},
    balanceQuoteAmounts: {},
    splitmainBalances: formatBalances(gqlPassThroughWallet.internalBalances),
    warehouseBalances: formatBalances(gqlPassThroughWallet.warehouseBalances),
    latestBlock: gqlPassThroughWallet.latestBlock,
    latestActivity: parseInt(gqlPassThroughWallet.latestActivity),
    parentEntityType,
    owner: getAddress(gqlPassThroughWallet.owner.id),
    paused: gqlPassThroughWallet.paused,
    passThroughAccount: getAddress(gqlPassThroughWallet.passThroughAccount.id),
    swapBalances: formatPassThroughWalletSwapBalances(
      gqlPassThroughWallet.passThroughSwapBalances,
    ),
    contractEarnings: formatGqlContractEarnings(
      gqlPassThroughWallet.contractEarnings,
    ),
  }
}
