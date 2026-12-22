import React, { useMemo } from 'react'

import AccountHistory from '~/components/account-detail/account-history/AccountHistory'
import SplitDetailView from '~/components/contract-detail/SplitDetailView'
import { KnownAccountTypesContext } from '~/components/knownAccountTypes'
import { useAppSelector } from '~/hooks/redux'
import { selectAccount, selectWeb3ConnectedAddress } from '~/store/splitsSlice'
import styles from '~/styles/components/account-detail/SplitDetail.module.scss'
import { IAccount, IAccountType } from '~/types'
import { isSplit } from '~/utils/splits'

const SplitDetail = ({ account }: { account: IAccount }): JSX.Element => {
  const { address, chainId } = account
  const split = useAppSelector((state) =>
    selectAccount(state, address, chainId),
  )

  if (!isSplit(split))
    throw new Error(`Wrong detail page for split: ${address}`)

  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)

  // The recipients as the views below want them: an account per recipient
  // with what it earned from this split. Both come from the split's own
  // data; no recipient is read.
  const recipientAccounts = useMemo(
    () =>
      split.recipients.map(
        ({ address }) =>
          ({
            type: 'user',
            address,
            chainId: split.chainId,
            isPartial: true,
            contractEarnings: {
              [split.address]: split.recipientEarnings?.[address] ?? {},
            },
          }) as IAccountType,
      ),
    [split.address, split.chainId, split.recipients, split.recipientEarnings],
  )

  // What each recipient is, for the icons in the list.
  const recipientTypes = useMemo(
    () =>
      split.recipients.reduce(
        (types, { address, type }) => {
          if (type) types[address.toLowerCase()] = type
          return types
        },
        {} as { [address: string]: IAccountType['type'] },
      ),
    [split.recipients],
  )

  return (
    <div className={styles.wrap}>
      <KnownAccountTypesContext.Provider value={recipientTypes}>
        <SplitDetailView
          split={split}
          viewingAsAddress={connectedAddress}
          recipientAccounts={recipientAccounts}
        />
      </KnownAccountTypesContext.Provider>

      <div className={styles.feed}>
        <AccountHistory account={account} />
      </div>
    </div>
  )
}

export default SplitDetail
