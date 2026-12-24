import React, { useCallback, useEffect, useRef, useState } from 'react'

import AccountType from '~/components/AccountType'
import ChainLogo from '~/components/ChainLogo'
import Link from '~/components/Link'
import LoadMore from '~/components/LoadMore'
import LoadingSpinner from '~/components/LoadingSpinner'
import SplitsAvatar from '~/components/SplitsAvatar'
import Tooltip from '~/components/Tooltip'
import AccountPopover from '~/components/account-preview/AccountPopover'
import SelectInput from '~/components/inputs/SelectInput'
import { CHAIN_INFO, SupportedChainId } from '~/constants/chains'
import {
  ContractList,
  ListedContract,
  Series,
  openContractList,
  storedContractList,
} from '~/data/contracts'
import { useDisplayName } from '~/hooks/useENS'
import { useAllChainIds } from '~/hooks/utils'
import { IAddress } from '~/types'
import { getAddress } from '~/utils/addresses'
import { displayTimeSince } from '~/utils/display'
import { captureException } from '~/utils/errors'

// Rows read at a time.
const PAGE_SIZE = 50

const TYPE_NAMES: { [type in ListedContract['type']]?: string } = {
  split: 'Split',
  splitV2: 'Split v2',
  splitV2o1: 'Split v2',
  splitV2o2: 'Split v2',
  liquidSplit: 'Liquid Split',
  waterfall: 'Waterfall',
  vesting: 'Vesting',
  swapper: 'Swapper',
  passThroughWallet: 'Pass-Through Wallet',
}

// The types on offer, each with the lists of the store it stands for. The
// store keeps the three generations of the newer split apart; here they
// are one type.
const TYPE_FILTERS: {
  id: string
  type: ListedContract['type']
  series: Series[]
}[] = [
  { id: 'split', type: 'split', series: ['split'] },
  {
    id: 'splitV2',
    type: 'splitV2',
    series: ['splitV2', 'splitV2o1', 'splitV2o2'],
  },
  { id: 'liquidSplit', type: 'liquidSplit', series: ['liquidSplit'] },
  { id: 'waterfall', type: 'waterfall', series: ['waterfall'] },
  { id: 'vesting', type: 'vesting', series: ['vesting'] },
  { id: 'swapper', type: 'swapper', series: ['swapper'] },
  {
    id: 'passThroughWallet',
    type: 'passThroughWallet',
    series: ['passThroughWallet'],
  },
]

const ALL = 'all'

// The contract as a link: its name if it has one, otherwise its address
// in full where the row has the room and shortened where it has not.
const ContractAddress = ({
  address,
  chainId,
}: {
  address: IAddress
  chainId: SupportedChainId
}): JSX.Element => {
  const full = useDisplayName(address, chainId, false)
  const short = useDisplayName(getAddress(address), chainId)
  const hasName = full.toLowerCase() !== address.toLowerCase()
  return (
    <AccountPopover account={{ address, chainId }}>
      <Link
        path={`/accounts/${address}?chainId=${chainId}`}
        className="whitespace-nowrap hover:underline"
      >
        {hasName ? (
          short
        ) : (
          <>
            <span className="hidden xl:inline">{getAddress(address)}</span>
            <span className="xl:hidden">{short}</span>
          </>
        )}
      </Link>
    </AccountPopover>
  )
}

const ContractRow = ({
  contract,
  hasNetwork,
}: {
  contract: ListedContract
  hasNetwork: boolean
}): JSX.Element => {
  const chainId = contract.chainId as SupportedChainId
  return (
    <tr className="text-xs even:bg-gray-100/40 sm:text-sm dark:even:bg-white/[3%]">
      <td className="p-2">
        <div className="flex min-w-0 items-center gap-2">
          <SplitsAvatar
            address={contract.address}
            chainId={chainId}
            fallbackType={contract.type}
            size={24}
            className="hidden shrink-0 sm:block"
          />
          <ContractAddress address={contract.address} chainId={chainId} />
        </div>
      </td>
      <td className="p-2">
        <div className="flex items-center gap-1.5">
          <AccountType type={contract.type} />
          <span className="hidden whitespace-nowrap sm:inline">
            {TYPE_NAMES[contract.type]}
          </span>
        </div>
      </td>
      {hasNetwork && (
        <td className="p-2">
          <Tooltip content={CHAIN_INFO[chainId]?.label ?? String(chainId)}>
            <ChainLogo chainId={chainId} size="sm" />
          </Tooltip>
        </td>
      )}
      <td className="whitespace-nowrap p-2 text-right text-gray-500 dark:text-gray-400">
        <div className="flex justify-end">
          {contract.created === undefined ? (
            // A chain without times for its blocks.
            <span>Block {contract.block.toLocaleString('en-US')}</span>
          ) : (
            <Tooltip
              content={new Date(contract.created * 1000).toLocaleString(
                undefined,
                { dateStyle: 'medium', timeStyle: 'short' },
              )}
            >
              <span>{displayTimeSince(contract.created)}</span>
            </Tooltip>
          )}
        </div>
      </td>
    </tr>
  )
}

// "Contracts": every contract in the order of its creation, newest first,
// on the chains that are not testnets; in testnet mode, on the testnets.
// Of one network or all, of one type or all. Nothing but the age is
// shown: no balances and no totals.
const ExploreContracts = (): JSX.Element => {
  const chainIds = useAllChainIds()
  const [network, setNetwork] = useState<SupportedChainId | typeof ALL>(ALL)
  const [type, setType] = useState<string>(ALL)
  // A network of the other mode is not on offer.
  const chosenNetwork =
    network !== ALL && chainIds.includes(network) ? network : ALL

  const [list, setList] = useState<ContractList>()
  const [rows, setRows] = useState<ListedContract[]>([])
  const [hasMore, setHasMore] = useState(false)
  const [isLoading, setIsLoading] = useState(false)
  const [hasFailed, setHasFailed] = useState(false)
  // Which list the rows on screen belong to: an answer for a list that
  // is no longer chosen is dropped.
  const shown = useRef(0)

  const chainKey = chainIds.join(',')
  useEffect(() => {
    const id = ++shown.current
    setList(undefined)
    setRows([])
    setHasMore(false)
    setHasFailed(false)
    setIsLoading(true)
    ;(async () => {
      const opened = await openContractList(
        storedContractList,
        chosenNetwork === ALL
          ? chainKey.split(',').map(Number)
          : [chosenNetwork],
        TYPE_FILTERS.find(({ id }) => id === type)?.series ?? ['all'],
      )
      const first = await opened.pager.next(PAGE_SIZE)
      if (id !== shown.current) return
      setList(opened)
      setRows(first.rows)
      setHasMore(first.hasMore)
    })()
      .catch((error) => {
        captureException(error)
        if (id === shown.current) setHasFailed(true)
      })
      .finally(() => {
        if (id === shown.current) setIsLoading(false)
      })
  }, [chainKey, chosenNetwork, type])

  const loadMore = useCallback(() => {
    if (!list) return
    const id = shown.current
    setIsLoading(true)
    list.pager
      .next(PAGE_SIZE)
      .then((more) => {
        if (id !== shown.current) return
        setRows((known) => [...known, ...more.rows])
        setHasMore(more.hasMore)
      })
      .catch((error) => {
        captureException(error)
        if (id === shown.current) setHasFailed(true)
      })
      .finally(() => {
        if (id === shown.current) setIsLoading(false)
      })
  }, [list])

  const hasNetwork = chosenNetwork === ALL

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-4 lg:flex-row lg:items-center lg:justify-between">
        <h2 className="text-xl font-medium lg:text-3xl">Contracts</h2>
        <div className="flex flex-col gap-2 text-sm sm:flex-row">
          <div className="sm:w-52">
            <SelectInput<SupportedChainId | typeof ALL>
              className="rounded-lg"
              selectedOption={chosenNetwork}
              emptyText="All networks"
              selectValue={setNetwork}
              options={[
                { value: ALL, display: () => <div>All networks</div> },
                ...chainIds.map((chainId) => ({
                  value: chainId,
                  display: () => (
                    <ChainLogo chainId={chainId} size="sm" withLabel />
                  ),
                })),
              ]}
            />
          </div>
          <div className="sm:w-52">
            <SelectInput<string>
              className="rounded-lg"
              selectedOption={type}
              emptyText="All types"
              selectValue={setType}
              options={[
                { value: ALL, display: () => <div>All types</div> },
                ...TYPE_FILTERS.map((filter) => ({
                  value: filter.id,
                  display: () => (
                    <div className="flex items-center gap-2">
                      <AccountType type={filter.type} />
                      <div>{TYPE_NAMES[filter.type]}</div>
                    </div>
                  ),
                })),
              ]}
            />
          </div>
        </div>
      </div>
      {hasFailed ? (
        <div className="text-sm">The contracts could not be loaded.</div>
      ) : (
        <>
          {list && (
            <div className="text-sm text-gray-500 dark:text-gray-400">
              {list.total.toLocaleString('en-US')}{' '}
              {list.total === 1 ? 'contract' : 'contracts'}
            </div>
          )}
          {rows.length > 0 && (
            <div className="no-scrollbar overflow-x-auto">
              <table className="w-full table-auto">
                <thead>
                  <tr className="text-left text-xs text-gray-500 dark:text-gray-400">
                    <th className="border-b border-black/10 p-2 font-normal dark:border-white/10">
                      Contract
                    </th>
                    <th className="border-b border-black/10 p-2 font-normal dark:border-white/10">
                      <span className="sr-only sm:not-sr-only">Type</span>
                    </th>
                    {hasNetwork && (
                      <th className="border-b border-black/10 p-2 font-normal dark:border-white/10">
                        <span className="sr-only sm:not-sr-only">Network</span>
                      </th>
                    )}
                    <th className="border-b border-black/10 p-2 text-right font-normal dark:border-white/10">
                      Created
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {rows.map((contract) => (
                    <ContractRow
                      key={`${contract.chainId}:${contract.address}`}
                      contract={contract}
                      hasNetwork={hasNetwork}
                    />
                  ))}
                </tbody>
              </table>
            </div>
          )}
          {list && rows.length === 0 && !isLoading && (
            <div className="text-sm">No contracts.</div>
          )}
          {!list && isLoading && <LoadingSpinner />}
          <LoadMore
            hasMore={hasMore}
            isLoading={isLoading}
            loadMore={loadMore}
          />
        </>
      )}
    </div>
  )
}

export default ExploreContracts
