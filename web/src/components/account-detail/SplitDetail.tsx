import React, { useEffect } from 'react'

import AccountHistory from '~/components/account-detail/account-history/AccountHistory'
import SplitDetailView from '~/components/contract-detail/SplitDetailView'
import { useAppSelector, useAppDispatch } from '~/hooks/redux'
import {
  splitsActions,
  selectAccount,
  selectAccounts,
  selectWeb3ConnectedAddress,
} from '~/store/splitsSlice'
import styles from '~/styles/components/account-detail/SplitDetail.module.scss'
import { loadAccounts } from '~/subgraph'
import { IAccount } from '~/types'
import { isSplit } from '~/utils/splits'

const SplitDetail = ({ account }: { account: IAccount }): JSX.Element => {
  const { address, chainId } = account
  const split = useAppSelector((state) =>
    selectAccount(state, address, chainId),
  )

  if (!isSplit(split))
    throw new Error(`Wrong detail page for split: ${address}`)

  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)

  const dispatch = useAppDispatch()
  const recipientAddresses = split.recipients.map(({ address }) => ({
    address,
    chainId: split.chainId,
  }))
  useEffect(() => {
    loadAccounts(recipientAddresses).then((accounts) => {
      dispatch(splitsActions.loadAccounts(accounts))
    })
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [dispatch, JSON.stringify(recipientAddresses)])

  const recipientAccounts = useAppSelector((state) =>
    selectAccounts(state, recipientAddresses),
  )

  return (
    <div className={styles.wrap}>
      <SplitDetailView
        split={split}
        viewingAsAddress={connectedAddress}
        recipientAccounts={recipientAccounts}
      />

      <div className={styles.feed}>
        <AccountHistory account={account} />
      </div>
    </div>
  )
}

export default SplitDetail
