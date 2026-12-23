import React from 'react'

import EmptyState from '~/components/EmptyState'
import { SecondarySegment } from '~/components/Segment'
import SelectableList from '~/components/SelectableList'
import UsdTotal from '~/components/UsdTotal'
import WithdrawFundsSection from '~/components/WithdrawFundsSection'
import { WithdrawProtectionStatus } from '~/components/wallet/WithdrawProtection'
import useParseTokens from '~/hooks/useParseTokens'
import { useUpstreamBalances } from '~/hooks/utils'
import { IBalance, IUser } from '~/types'
import { checkForBalance } from '~/utils/account'
import { addTokenValues, displayUsdTotal } from '~/utils/pricing'
import { getUserBalances, getUserEarnings } from '~/utils/users'
export const UserEarnings = ({
  user,
  render,
}: {
  user: IUser
  render?: (withdrawn: IBalance, balances: IBalance) => JSX.Element
}): JSX.Element => {
  const { parseTokensToCurrency } = useParseTokens()

  const earnings = getUserEarnings(user)

  const totalEarningsSummary = parseTokensToCurrency.summary(
    earnings,
    user.chainId,
  )
  const totalWithdrawnSummary = parseTokensToCurrency.summary(
    user.withdrawn,
    user.chainId,
  )
  const { totalSummary: upstreamSummary, userBalances } = useUpstreamBalances({
    users: [user],
  })

  const hasUpstreamBalance =
    Object.keys(userBalances).length > 0 &&
    userBalances[0].accountBalances.some(({ balance }) =>
      checkForBalance(balance),
    )

  if (render) return render(user.withdrawn, getUserBalances(user))

  return (
    <SecondarySegment
      title={'Total earned'}
      count={
        <UsdTotal
          total={addTokenValues(totalEarningsSummary, upstreamSummary)}
        />
      }
      body={
        <>
          <WithdrawProtectionStatus address={user.address} className="mb-4" />
          {checkForBalance(user.splitmainBalances) ||
          checkForBalance(user.withdrawn) ||
          checkForBalance(user.warehouseBalances) ||
          hasUpstreamBalance ? (
            <div className="space-y-6">
              {(checkForBalance(user.splitmainBalances) ||
                checkForBalance(user.warehouseBalances) ||
                hasUpstreamBalance) && (
                <WithdrawFundsSection
                  user={user}
                  title={`Balances`}
                  showTooltip={true}
                />
              )}
              {checkForBalance(user.withdrawn) && (
                <SelectableList
                  title={'Withdrawn'}
                  chainId={user.chainId}
                  count={displayUsdTotal(totalWithdrawnSummary)}
                  listItems={Object.keys(user.withdrawn).map((token) => {
                    return {
                      id: token,
                      token,
                      amount: user.withdrawn[token],
                    }
                  })}
                />
              )}
            </div>
          ) : (
            <EmptyState textSize="xs">
              Earnings will show up here once this account has received funds
              from any upstream contracts.
            </EmptyState>
          )}
        </>
      }
    />
  )
}
