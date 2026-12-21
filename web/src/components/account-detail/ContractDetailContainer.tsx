import React from 'react'

import RelatedAccountsTable from '~/components/RelatedAccountsTable'
import { Tabs, TabsContent } from '~/components/ui/tabs'
import { IAccount } from '~/types'

const ContractDetailContainer = ({
  account,
  contractTabTitle,
  contractBody,
  relatedAccountsTitle = 'Earning From',
}: {
  account: IAccount
  contractTabTitle: string
  contractBody: JSX.Element
  relatedAccountsTitle?: string
}): JSX.Element => {
  return (
    <div className="space-y-6 rounded-3xl bg-white p-6 dark:bg-black">
      <Tabs
        defaultValue="module"
        options={[
          {
            value: 'module',
            display: contractTabTitle,
          },
          {
            value: 'accounts',
            display: relatedAccountsTitle,
          },
        ]}
      >
        <>
          <TabsContent value="module">
            <div className="space-y-2">{contractBody}</div>
          </TabsContent>
          <TabsContent value="accounts">
            <RelatedAccountsTable accounts={[account]} isLoading={false} />
          </TabsContent>
        </>
      </Tabs>
    </div>
  )
}

export default ContractDetailContainer
