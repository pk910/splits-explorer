import { isEmpty, zipWith } from 'lodash'
import { getAddress } from 'viem'
import { mainnet } from 'viem/chains'
import { normalize } from 'viem/ens'

import { CHAIN_INFO, SupportedChainId } from '~/constants/chains'
import { PendingCalls } from '~/store/ensSlice'
import { IAccount } from '~/types'
import { getReadPublicClient } from '~/utils/requests'
import { getReadReverseRecordsContract } from '~/utils/reverseRecords'

// The same client as every other read on Ethereum, so that ENS lookups are
// batched with them.
export const ensPublicClient = getReadPublicClient(mainnet.id)
export const reverseRecords = getReadReverseRecordsContract({
  publicClient: ensPublicClient,
})

export const reverseENSLookup = async (
  accounts: IAccount[],
): Promise<(string | undefined)[] | undefined> => {
  if (!reverseRecords) return

  // Step 1: mainnet reverse resolution
  const ensNames = (await reverseRecords.read.getNames([
    accounts.map((a) => a.address),
  ])) as string[]

  const ensMappings = zipWith(accounts, ensNames, (account, ens) => ({
    account,
    ens,
  }))

  return await Promise.all(
    ensMappings.map(async ({ account, ens }) => {
      const { address, chainId } = account
      try {
        if (isEmpty(ens) || normalize(ens) !== ens) {
          return
        }
      } catch {
        return
      }

      // Step 2: chain forward resolution
      if (CHAIN_INFO[chainId].supportsEns) {
        const coinType = CHAIN_INFO[chainId].ensCoinType
        const chainForwardAddress = await ensPublicClient.getEnsAddress({
          name: normalize(ens),
          coinType: BigInt(coinType),
        })

        if (chainForwardAddress) {
          if (chainForwardAddress.toLowerCase() === address.toLowerCase()) {
            return ens
          } else {
            return
          }
        }
      }

      // Step 3a: mainnet forward resolution
      const mainnetForwardAddress = await ensPublicClient.getEnsAddress({
        name: normalize(ens),
      })
      if (
        !mainnetForwardAddress ||
        mainnetForwardAddress.toLowerCase() !== address.toLowerCase()
      ) {
        return
      }

      // Step 3b: mainnet smart contract check
      const bytecode = await ensPublicClient.getBytecode({ address })
      if (bytecode) {
        return
      }

      return ens
    }),
  )
}

export const getAccountsFromPendingCalls = (
  pendingCalls: PendingCalls,
): IAccount[] => {
  const accounts: IAccount[] = Object.entries(pendingCalls).flatMap(
    ([chainId, calls]) =>
      Object.keys(calls).map((address) => ({
        address: getAddress(address),
        chainId: parseInt(chainId) as SupportedChainId,
      })),
  )

  return accounts
}
