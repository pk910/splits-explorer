import { isEmpty } from 'lodash'

import { SupportedChainId } from '~/constants/chains'
import { loadAccount } from '~/subgraph'
import { IAccountType } from '~/types'
import { validateSplit, validateSwapper } from '~/utils/account'
import { displayVestingPeriod } from '~/utils/display'
import { getReadPublicClient } from '~/utils/requests'
import { getTokenData } from '~/utils/tokens'

export async function getSubtitle(
  account: IAccountType,
  chainId: SupportedChainId,
): Promise<{ text: string; value: string } | undefined> {
  switch (account.type) {
    case 'user':
      return
    case 'split':
    case 'splitV2':
    case 'splitV2o1':
    case 'splitV2o2':
      return {
        text: 'Recipients',
        value: account.recipients.length.toString(),
      }
    case 'swapper': {
      const readPublicClient = getReadPublicClient(chainId)
      const tokenData = await getTokenData(
        chainId,
        account.tokenToBeneficiary,
        readPublicClient,
      ).catch(() => {
        return undefined
      })
      return tokenData
        ? { text: 'Output Tokens', value: tokenData.symbol }
        : undefined
    }
    case 'waterfall':
      return {
        text: 'Tranches',
        value: account.tranches.length.toString(),
      }
    case 'liquidSplit':
      return {
        text: 'Recipients',
        value: account.holders.length.toString(),
      }
    case 'passThroughWallet': {
      if (account.parentEntityType === 'diversifier') {
        const passThroughAccount = await loadAccount(
          account.passThroughAccount,
          chainId,
        )
        const split = validateSplit(passThroughAccount)
        if (!split) return

        const readPublicClient = getReadPublicClient(chainId)
        const tokenSymbols = new Set(
          await Promise.all(
            split.recipients.map(async (recipient) => {
              return loadAccount(recipient.address, chainId)
                .then((account) => {
                  const swapper = validateSwapper(account)
                  if (!swapper) return

                  return swapper.tokenToBeneficiary
                })
                .then((token) => {
                  if (!token) return
                  return getTokenData(chainId, token, readPublicClient).then(
                    ({ symbol }) => symbol,
                  )
                })
            }),
          ),
        )
        return {
          text: 'Output tokens',
          value: Array.from(tokenSymbols)
            .filter((s) => !isEmpty(s))
            .join(', '),
        }
      } else {
        return undefined
      }
    }
    case 'vesting': {
      return {
        text: 'Vesting period',
        value: displayVestingPeriod(account.vestingPeriod),
      }
    }
  }
}
