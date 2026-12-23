'use client'

import React, { useMemo, useState } from 'react'

import { useQuery } from '@tanstack/react-query'

import CopyableAddress from '~/components/CopyableAddress'
import Group from '~/components/Group'
import LoadingSpinner from '~/components/LoadingSpinner'
import TokenLogo from '~/components/TokenLogo'
import Input from '~/components/inputs/Input'
import InputRow from '~/components/inputs/InputRow'
import NetworkSelectInput from '~/components/inputs/custom/NetworkSelectInput'
import Button from '~/components/ui/button'
import { CHAIN_INFO, SupportedChainId } from '~/constants/chains'
import {
  ListedToken,
  PriceEntry,
  loadPriceEntries,
  loadTokenList,
} from '~/data/prices'
import { PriceSource } from '~/data/records/splits/v1/files_pb'
import { getLogoUri } from '~/store/tokensSlice'
import { IAddress } from '~/types'
import { getAddress } from '~/utils/addresses'
import { displayCurrency } from '~/utils/display'
import { describeAge } from '~/utils/indexedAge'
import { cn } from '~/utils/tailwind-utils'

const ROWS_PER_PAGE = 50
const ZERO_ADDRESS = `0x${'0'.repeat(40)}`

const SOURCE_NAMES: { [source: number]: string } = {
  [PriceSource.DEFILLAMA]: 'DefiLlama',
  [PriceSource.DEXSCREENER]: 'DexScreener',
  [PriceSource.COINGECKO]: 'CoinGecko',
}

// "$1,234.56", and four digits that count for a price below a dollar.
const usd = (price: number): string =>
  price >= 1
    ? displayCurrency(price)
    : `$${price.toLocaleString('en-US', { maximumSignificantDigits: 4 })}`

type Row = ListedToken & { price?: PriceEntry }

// The tokens of the chain with their prices: those with a price first,
// each part by symbol. A priced token the list does not name is a row too.
const rowsOf = (tokens: ListedToken[], prices: PriceEntry[]): Row[] => {
  const priceOf = new Map(prices.map((price) => [price.token, price]))
  const listed = new Set(tokens.map((token) => token.address))
  const rows: Row[] = [
    ...tokens.map((token) => ({ ...token, price: priceOf.get(token.address) })),
    ...prices
      .filter((price) => !listed.has(price.token))
      .map((price) => ({ address: price.token, price })),
  ]
  const bySymbol = (a: Row, b: Row) =>
    (a.symbol ?? '\uffff').localeCompare(b.symbol ?? '\uffff') ||
    a.address.localeCompare(b.address)
  return [
    ...rows.filter((row) => row.price).sort(bySymbol),
    ...rows.filter((row) => !row.price).sort(bySymbol),
  ]
}

// The tokens the store knows on one network, with the prices it keeps for
// them. Nothing is read before the tab is opened, and then the files of
// the chosen network only.
const TokensTab = ({
  chainId,
  setChainId,
}: {
  chainId: SupportedChainId
  setChainId: (chainId: SupportedChainId) => void
}): JSX.Element => {
  const { data, dataUpdatedAt, isError } = useQuery({
    queryKey: ['status-tokens', chainId],
    queryFn: async () => {
      const [tokens, prices] = await Promise.all([
        loadTokenList(chainId),
        loadPriceEntries(chainId),
      ])
      return { tokens, prices: prices ?? null }
    },
    staleTime: 5 * 60_000,
  })

  const [query, setQuery] = useState('')
  const [page, setPage] = useState(0)

  const rows = useMemo(
    () => (data ? rowsOf(data.tokens, data.prices?.prices ?? []) : []),
    [data],
  )
  const wanted = query.trim().toLowerCase()
  const matching = useMemo(
    () =>
      wanted
        ? rows.filter(
            (row) =>
              row.symbol?.toLowerCase().includes(wanted) ||
              row.address.includes(wanted),
          )
        : rows,
    [rows, wanted],
  )
  const pages = Math.max(1, Math.ceil(matching.length / ROWS_PER_PAGE))
  const shownPage = Math.min(page, pages - 1)
  const shown = matching.slice(
    shownPage * ROWS_PER_PAGE,
    (shownPage + 1) * ROWS_PER_PAGE,
  )

  const hasPrices = !!data?.prices
  const now = dataUpdatedAt / 1000
  const native = CHAIN_INFO[chainId].nativeCurrency.symbol

  return (
    <div className="space-y-4">
      <Group>
        <InputRow
          label="Network"
          input={
            <NetworkSelectInput
              selectedOption={chainId}
              emptyText="Select a network"
              selectValue={(value) => {
                setChainId(value)
                setPage(0)
              }}
            />
          }
        />
      </Group>
      {!data ? (
        isError ? (
          <div className="text-sm">The tokens could not be loaded.</div>
        ) : (
          <LoadingSpinner />
        )
      ) : (
        <>
          <div className="text-sm">
            {rows.length.toLocaleString()} tokens
            {data.prices
              ? `, ${rows.filter((row) => row.price).length.toLocaleString()} with a price, prices as of ${new Date(
                  data.prices.time * 1000,
                ).toLocaleString(undefined, {
                  dateStyle: 'medium',
                  timeStyle: 'short',
                })}`
              : '. Prices are not kept for this network.'}
          </div>
          <Input
            placeholder="Symbol or address"
            value={query}
            onChange={(event) => {
              setQuery(event.target.value)
              setPage(0)
            }}
            onClearInput={() => setQuery('')}
          />
          <div className="no-scrollbar overflow-x-scroll">
            <table className="w-full">
              <thead>
                <tr className="text-left text-xs">
                  {[
                    'Token',
                    'Address',
                    ...(hasPrices ? ['Price', 'Age', 'Source'] : []),
                  ].map((title) => (
                    <th
                      key={title}
                      className={cn(
                        'border-b border-black/10 p-2 font-normal dark:border-white/10',
                        title === 'Price' && 'text-right',
                      )}
                    >
                      {title}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {shown.map((row) => (
                  <tr
                    key={row.address}
                    className="text-xs even:bg-gray-100/40 dark:even:bg-white/[3%]"
                  >
                    <td className="whitespace-nowrap p-2">
                      <div className="flex items-center gap-2">
                        <TokenLogo
                          key={`${chainId}:${row.address}`}
                          tokenMetadata={{
                            logoUri: getLogoUri(
                              chainId,
                              getAddress(row.address),
                            ),
                            symbol: row.symbol ?? '',
                          }}
                          size={20}
                        />
                        <div>
                          {row.symbol ??
                            (row.address === ZERO_ADDRESS ? native : '')}
                        </div>
                      </div>
                    </td>
                    <td className="p-2 font-mono">
                      {row.address === ZERO_ADDRESS ? (
                        <span className="text-gray-500 dark:text-gray-400">
                          the network&apos;s own currency
                        </span>
                      ) : (
                        <CopyableAddress
                          address={getAddress(row.address) as IAddress}
                          chainId={chainId}
                          shorten={false}
                        />
                      )}
                    </td>
                    {hasPrices && (
                      <>
                        <td className="whitespace-nowrap p-2 text-right tabular-nums">
                          {row.price ? usd(row.price.usd) : ''}
                        </td>
                        <td className="whitespace-nowrap p-2">
                          {row.price
                            ? describeAge(Math.max(now - row.price.time, 0))
                            : ''}
                        </td>
                        <td className="whitespace-nowrap p-2">
                          {row.price
                            ? (SOURCE_NAMES[row.price.source] ?? 'other')
                            : ''}
                        </td>
                      </>
                    )}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          {matching.length === 0 && (
            <div className="text-center text-sm">No tokens</div>
          )}
          {pages > 1 && (
            <div className="flex items-center justify-end gap-2 text-xs">
              <div className="text-gray-500 dark:text-gray-400">
                {(shownPage * ROWS_PER_PAGE + 1).toLocaleString()} to{' '}
                {(shownPage * ROWS_PER_PAGE + shown.length).toLocaleString()} of{' '}
                {matching.length.toLocaleString()}
              </div>
              <Button
                size="xs"
                variant="secondary"
                isDisabled={shownPage === 0}
                onClick={() => setPage(shownPage - 1)}
              >
                Previous
              </Button>
              <Button
                size="xs"
                variant="secondary"
                isDisabled={shownPage >= pages - 1}
                onClick={() => setPage(shownPage + 1)}
              >
                Next
              </Button>
            </div>
          )}
        </>
      )}
    </div>
  )
}

export default TokensTab
