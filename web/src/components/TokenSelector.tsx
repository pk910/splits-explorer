import * as React from 'react'

import { Listbox } from '@headlessui/react'
import { ChevronDownIcon, ChevronUpIcon } from '@heroicons/react/20/solid'
import { UseFormSetValue } from 'react-hook-form'

import TokenLogo from '~/components/TokenLogo'
import { ZERO } from '~/constants/splits'
import { useTokenMetadata } from '~/hooks/useTokens'
import { IBalance } from '~/types'
import { displayBigNumber } from '~/utils/display'

export default function TokenSelector({
  wallet,
  allowedTokens,
  token,
  setValue,
}: {
  wallet: IBalance
  allowedTokens?: string[]
  token: string
  // figure out how to get union or parameterized type working
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  setValue: UseFormSetValue<any>
}): JSX.Element {
  if (!wallet) return <></>
  const selectedToken = {
    token,
    amount: wallet[token],
  }
  const tokenList = Object.keys(wallet)
    .map((token) => ({
      token,
      amount: wallet[token],
    }))
    .filter((tokenData) =>
      allowedTokens && allowedTokens.length > 0
        ? allowedTokens.includes(tokenData.token)
        : true,
    )
  const setSelectedToken = (newToken: typeof selectedToken) =>
    setValue('token', newToken.token)

  return (
    <Listbox value={selectedToken} onChange={setSelectedToken}>
      {({ open }) => (
        <div className="space-y-1.5">
          <div className="text-xs">Token</div>
          <div className={'relative'}>
            <Listbox.Button
              className={
                'flex w-full items-center space-x-2 rounded border border-gray-200 px-2 py-2 focus:outline-none dark:border-gray-700'
              }
            >
              <TokenDataDisplay token={selectedToken} />
              {open ? (
                <ChevronUpIcon className="w-h h-5 opacity-50" />
              ) : (
                <ChevronDownIcon className={'h-5 w-5 opacity-50'} />
              )}
            </Listbox.Button>
            <Listbox.Options
              className={
                'absolute top-9 z-40 mt-1 max-h-60 w-full overflow-y-scroll rounded border border-gray-200 bg-white shadow-lg focus:outline-none dark:border-gray-700 dark:bg-gray-800'
              }
            >
              {tokenList.map((token, idx) => (
                <Listbox.Option key={idx} value={token}>
                  {({ active }) => (
                    <TokenSelectorOption active={active} token={token} />
                  )}
                </Listbox.Option>
              ))}
            </Listbox.Options>
          </div>
        </div>
      )}
    </Listbox>
  )
}

function TokenSelectorOption({
  token,
  active,
}: {
  token: { token: string; amount?: bigint }
  active: boolean
}) {
  return (
    <div
      className={`flex cursor-pointer items-center space-x-2 px-3 py-2 transition ${
        active && `bg-gray-50 dark:bg-gray-700`
      }`}
    >
      <TokenDataDisplay token={token} />
    </div>
  )
}

function TokenDataDisplay({
  token,
}: {
  token: { token: string; amount?: bigint }
}) {
  const tokenMetadata = useTokenMetadata(token.token)
  const symbol = tokenMetadata?.symbol
  const displayAmount = displayBigNumber({
    amount: token.amount ?? ZERO,
    tokenDecimals: tokenMetadata?.decimals,
  })

  return (
    <>
      <TokenLogo tokenMetadata={tokenMetadata} size={20} />
      <div
        className={'flex flex-grow items-center space-x-2 text-left text-sm'}
      >
        <div className={'flex-grow font-medium'}>{symbol}</div>
        <div className={'flex text-xs opacity-50'}>
          {displayAmount} available
        </div>
      </div>
    </>
  )
}
