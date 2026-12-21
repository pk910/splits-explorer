import React from 'react'

import AllTokens from '~/components/AllTokens'
import RelatedAccountsTable from '~/components/RelatedAccountsTable'
import Segment from '~/components/Segment'
import AccountHeader from '~/components/account-detail/AccountHeader'
import { UserEarnings } from '~/components/account-detail/account-earnings/UserEarnings'
import AccountHistory from '~/components/account-detail/account-history/AccountHistory'
import TwoColumnLayout from '~/components/page-layouts/TwoColumnLayout'
import { useAppSelector } from '~/hooks/redux'
import { selectAccount } from '~/store/splitsSlice'
import { IAccount } from '~/types'

const UserDetail = ({ account }: { account: IAccount }): JSX.Element => {
  const { address, chainId } = account
  const user = useAppSelector((state) => selectAccount(state, address, chainId))
  if (user?.type !== 'user')
    throw new Error(`Wrong detail page for user: ${address}`)

  return (
    <TwoColumnLayout
      header={<AccountHeader account={account} />}
      leftColumn={
        <>
          <Segment
            title={'Related Contracts'}
            body={
              <RelatedAccountsTable accounts={[account]} isLoading={false} />
            }
          />
          <AccountHistory account={account} />
        </>
      }
      rightColumn={
        <>
          <UserEarnings user={user} />
          <AllTokens account={user} />
        </>
      }
    />
  )
}

export default UserDetail
