import React from 'react'

import RelatedAccountsTable from '~/components/RelatedAccountsTable'
import AccountHeader from '~/components/account-detail/AccountHeader'
import AddMissingTokens from '~/components/account-detail/AddMissingTokens'
import SplitRecipients from '~/components/account-detail/SplitRecipients'
import { VestingEarnings } from '~/components/account-detail/account-earnings/VestingEarnings'
import AccountHistory from '~/components/account-detail/account-history/AccountHistory'
import TwoColumnLayout from '~/components/page-layouts/TwoColumnLayout'
import { Tabs, TabsContent } from '~/components/ui/tabs'
import { useAppSelector } from '~/hooks/redux'
import { selectAccount } from '~/store/splitsSlice'
import { IAccount } from '~/types'

const VestingModuleDetail = ({
  account,
}: {
  account: IAccount
}): JSX.Element => {
  const { address, chainId } = account
  const vestingModule = useAppSelector((state) =>
    selectAccount(state, address, chainId),
  )

  if (vestingModule?.type !== 'vesting')
    throw new Error(`Wrong detail page for vesting module: ${address}`)

  return (
    <TwoColumnLayout
      header={<AccountHeader account={account} />}
      leftColumn={
        <>
          <VestingEarnings vestingModule={vestingModule} />
          <div className="flex justify-end">
            <AddMissingTokens account={vestingModule} />
          </div>
          <AccountHistory account={account} />
        </>
      }
      rightColumn={
        <div className="space-y-6 rounded-3xl bg-white p-6 text-sm dark:bg-black">
          <Tabs
            defaultValue="beneficiary"
            options={[
              {
                value: 'beneficiary',
                display: 'Beneficiary',
              },
              {
                value: 'upstream',
                display: 'Upstream',
              },
            ]}
          >
            <TabsContent value="beneficiary">
              <div className="-mt-6 pt-2">
                <SplitRecipients
                  id={vestingModule.address}
                  chainId={chainId}
                  recipients={[
                    {
                      address: vestingModule.beneficiary,
                      ownership: 1000000,
                    },
                  ]}
                  displayMenu={false}
                />
              </div>
            </TabsContent>
            <TabsContent value="accounts">
              <RelatedAccountsTable
                accounts={[account]}
                isLoading={false}
                hideSearch
                hideSort
              />
            </TabsContent>
          </Tabs>
        </div>
      }
    />
  )
}

export default VestingModuleDetail
