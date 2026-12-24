import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react'

import { Listbox } from '@headlessui/react'
import {
  ChevronDownIcon,
  ArrowUpIcon,
  ArrowDownIcon,
  BarsArrowDownIcon,
  BarsArrowUpIcon,
  CheckIcon,
  ChevronLeftIcon,
  ChevronRightIcon,
} from '@heroicons/react/20/solid'
import {
  ColumnSort,
  createColumnHelper,
  flexRender,
  getCoreRowModel,
  getFilteredRowModel,
  getPaginationRowModel,
  getSortedRowModel,
  HeaderContext,
  SortingState,
  Table,
  useReactTable,
} from '@tanstack/react-table'

import {
  Filter,
  RelatedAccountsTableData,
} from '~/components/RelatedAccountsTable'
import {
  AccountLastActivity,
  AccountName,
  AccountTotalEarnings,
} from '~/components/account-preview/AccountPreview'
import DebouncedInput from '~/components/inputs/DebouncedInput'
import { loadAccountPreview } from '~/data'
import { loadPriceEntries } from '~/data/prices'
import { useAppDispatch, useAppSelector } from '~/hooks/redux'
import { useDisplayNames } from '~/hooks/useENS'
import { useHasScrolled, useOnScreen } from '~/hooks/useOnScreen'
import useParseTokens from '~/hooks/useParseTokens'
import { selectTokensMultichain, tokensActions } from '~/store/tokensSlice'
import { IAccount, IAccountType } from '~/types'
import { customStringify } from '~/utils'
import {
  checkForBalance,
  dedupAccounts,
  getAccountBalances,
  getAccountEarnings,
} from '~/utils/account'
import { captureException } from '~/utils/errors'
import { SHOW_USD_VALUES, displayUsd, displayUsdTotal } from '~/utils/pricing'

const NOTHING = { value: 0, priced: 0, unpriced: 0 }

const PAGE_SIZE = 20

type ContractsTableData = RelatedAccountsTableData & {
  totalEarnings: number
  totalBalance: number
  displayName: string
  // The contract with the totals and last activity of its own file, once
  // that is read.
  loaded?: IAccountType
}

// What a listed contract has earned and when it was last active is in the
// contract's own file. It is read for rows on screen. Before the visitor
// scrolls, only for this many rows, so that opening a page reads a bounded
// number of files.
const FIRST_ROWS = 10

const accountKey = ({ address, chainId }: IAccount): string =>
  `${chainId}:${address}`

// A row of the table. Tells when it has been on screen.
const ContractRow = ({
  enabled,
  onVisible,
  children,
}: {
  enabled: boolean
  onVisible: () => void
  children: React.ReactNode
}): JSX.Element => {
  const ref = useRef<HTMLTableRowElement>(null)
  const wasOnScreen = useOnScreen(ref, enabled)
  useEffect(() => {
    if (wasOnScreen) onVisible()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [wasOnScreen])
  return (
    <tr
      ref={ref}
      className="group align-top text-xs even:bg-gray-100/40 dark:even:bg-white/[3%]"
    >
      {children}
    </tr>
  )
}

const ValuePlaceholder = (): JSX.Element => (
  <div className="ml-auto h-4 w-14 animate-pulse rounded bg-black/5 dark:bg-white/5" />
)

const ContractsTable = ({
  relatedContracts,
  walletFilters,
  hideSearch = false,
  hideSort = false,
}: {
  relatedContracts: RelatedAccountsTableData[]
  walletFilters: Filter[]
  hideSort?: boolean
  hideSearch?: boolean
}): JSX.Element => {
  const initialSorting = [
    {
      id: 'lastActivity',
      desc: true,
    },
  ]
  const [sorting, setSorting] = useState<SortingState>(initialSorting)
  const currentSort = sorting[0]

  const [globalFilter, setGlobalFilter] = useState('')

  const { parseTokensToCurrency } = useParseTokens()
  // The sums are worked out again when a price arrives.
  const prices = useAppSelector(selectTokensMultichain)

  const columnHelper = createColumnHelper<ContractsTableData>()

  const serializedData = customStringify(relatedContracts)

  const allAccounts = useMemo(
    () => dedupAccounts(relatedContracts.map((row) => row.account)),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [serializedData],
  )
  const accountDisplayNames = useDisplayNames(allAccounts).reduce(
    (acc, name, index) => {
      const account = allAccounts[index]
      acc[`${account.address}-${account.chainId}`] = name
      return acc
    },
    {} as { [address: string]: string },
  )

  const accountDisplayNamesString = customStringify(accountDisplayNames)
  const [loadedAccounts, setLoadedAccounts] = useState<{
    [key: string]: IAccountType
  }>({})
  const requested = useRef(new Set<string>())
  const hasScrolled = useHasScrolled()
  const appDispatch = useAppDispatch()
  const loadRow = useCallback((account: IAccount) => {
    const key = accountKey(account)
    if (requested.current.has(key)) return
    requested.current.add(key)
    loadAccountPreview(account.address, account.chainId)
      .then((loaded) => {
        if (!loaded) return
        setLoadedAccounts((known) => ({ ...known, [key]: loaded }))
        // The row shows what the contract earned in dollars. Nothing else
        // on the page asks for the prices of its tokens. Only tokens that
        // have a price are asked for: the others add nothing to the sum.
        const held = [
          ...Object.keys(getAccountEarnings(loaded)),
          ...Object.keys(getAccountBalances(loaded) ?? {}),
        ]
        return loadPriceEntries(account.chainId).then((prices) => {
          const priced = new Set<string>(
            prices?.prices.map((price) => price.token),
          )
          const tokens = held.filter((token) => priced.has(token.toLowerCase()))
          if (tokens.length > 0)
            appDispatch(
              tokensActions.addPricingCall({
                chainId: account.chainId,
                tokens: [...new Set(tokens)],
              }),
            )
        })
      })
      .catch(captureException)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  const contractsTableData: ContractsTableData[] = useMemo(() => {
    return relatedContracts.map((row) => {
      // The sums are the contract's own; its live balances were read with
      // the list.
      const fromFile = loadedAccounts[accountKey(row.account)]
      const loaded =
        fromFile &&
        ({
          ...fromFile,
          ...('balances' in row.account && { balances: row.account.balances }),
        } as IAccountType)
      const account = loaded ?? row.account
      const totalBalance = checkForBalance(getAccountBalances(account))
        ? parseTokensToCurrency(
            getAccountBalances(account) ?? {},
            account.chainId,
          )
        : 0
      const totalEarnings = parseTokensToCurrency(
        getAccountEarnings(account),
        account.chainId,
      )
      return {
        ...row,
        loaded,
        totalEarnings,
        totalBalance,
        displayName:
          accountDisplayNames[`${account.address}-${account.chainId}`] ??
          row.account.address,
      }
    })
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [relatedContracts, accountDisplayNamesString, loadedAccounts, prices])

  const columns = useMemo(() => {
    return [
      columnHelper.accessor((row) => row.displayName, {
        id: 'name',
        header: 'Name',
        cell: function NameCell(ctx) {
          return (
            <AccountName
              account={ctx.row.original.account}
              parentAccountAddress={ctx.row.original.parentAddress}
            />
          )
        },
        footer: function ContractsFooterCell({
          table,
        }: HeaderContext<ContractsTableData, string>) {
          return (
            <div className="font-normal">
              Total: {table.getFilteredRowModel().rows.length} contracts
            </div>
          )
        },
      }),
      columnHelper.accessor((row) => row.totalEarnings, {
        id: 'total',
        header: 'Total',
        maxSize: 70,
        cell: function TotalEarningsCell(ctx) {
          if (!ctx.row.original.loaded) return <ValuePlaceholder />
          return (
            <AccountTotalEarnings
              totalBalance={ctx.row.original.totalBalance}
              totalEarnings={ctx.getValue()}
            />
          )
        },
        footer: function TotalEarningsFooterCell({
          table,
        }: HeaderContext<ContractsTableData, number>) {
          // The sum covers the contracts whose own file has been read.
          const rows = table.getFilteredRowModel().rows
          const loaded = rows.filter((row) => row.original.loaded)
          const sumEarned = loaded.reduce(
            (acc, row) => acc + Number(row.getValue('total')),
            0,
          )
          return (
            <div className="text-right font-normal">
              {displayUsd(sumEarned) || displayUsdTotal(NOTHING)}
              {loaded.length < rows.length && (
                <div className="text-gray-400 dark:text-gray-500">
                  {loaded.length} of {rows.length} contracts
                </div>
              )}
            </div>
          )
        },
      }),
      // Shown: when the contract was last active, from its own file. Sorted
      // by what is known for every row before any contract's file is read:
      // the address's newest activity from the contract, then the block in
      // which it got its role.
      columnHelper.accessor(
        (row) => row.account.listedOrder ?? row.account.latestBlock,
        {
          id: 'lastActivity',
          header: 'Last activity',
          maxSize: 100,
          cell: function LastActivityCell(ctx) {
            const { loaded } = ctx.row.original
            if (!loaded) return <ValuePlaceholder />
            return <AccountLastActivity account={loaded} />
          },
          footer: '',
        },
      ),
    ]
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  const columnFilters = useMemo(() => {
    const selectedWalletFilters = walletFilters.filter((f) => f.selected)
    return [
      ...(selectedWalletFilters.length > 0
        ? [
            {
              id: 'wallets',
              value: new Set(
                selectedWalletFilters.map((wallet) => wallet.name),
              ),
            },
          ]
        : []),
    ]
  }, [walletFilters])

  const table = useReactTable<ContractsTableData>({
    data: contractsTableData,
    columns,
    state: {
      sorting,
      globalFilter,
      columnFilters,
      // The total is a USD amount
      columnVisibility: { total: SHOW_USD_VALUES },
    },
    initialState: {
      pagination: {
        pageSize: PAGE_SIZE,
        pageIndex: 0,
      },
    },
    onSortingChange: setSorting,
    getCoreRowModel: getCoreRowModel(),
    getSortedRowModel: getSortedRowModel(),
    onGlobalFilterChange: setGlobalFilter,
    getFilteredRowModel: getFilteredRowModel(),
    getPaginationRowModel: getPaginationRowModel(),
    enableHiding: true,
    globalFilterFn: 'includesString',
  })

  const setSortingId = (id: string) => {
    setSorting([
      {
        id,
        desc: id === currentSort.id ? !currentSort.desc : true,
      },
    ])
  }

  const numRows = table.getFilteredRowModel().rows.length
  const showPagination = numRows > PAGE_SIZE

  return (
    <div className="no-scrollbar w-full overflow-x-scroll">
      <div className="mt-4 flex items-stretch justify-between">
        {!hideSearch && (
          <DebouncedInput
            value={globalFilter ?? ''}
            onChange={(value) => setGlobalFilter(String(value))}
            className="hidden rounded bg-black/5 px-1.5 py-1 text-xs transition placeholder:text-black/40 focus:bg-transparent focus:outline-none focus:ring-1 focus:ring-black/20 lg:flex dark:bg-white/5 dark:placeholder:text-white/40 dark:focus:ring-white/30"
            placeholder="Search"
          />
        )}
        <div className="flex w-full items-center justify-end space-x-4">
          {!hideSort && (
            <div className="hidden lg:flex">
              <SortDropdown
                table={table}
                setSortingId={setSortingId}
                setSorting={setSorting}
                currentSort={currentSort}
              />
            </div>
          )}
          {showPagination && <Pagination table={table} pageSize={PAGE_SIZE} />}
        </div>
      </div>
      <div className="my-2">
        {table.getRowModel().rows.length === 0 ? (
          <div className={'p-3.5 text-center text-sm'}>No results</div>
        ) : (
          <table className="w-full table-fixed">
            <thead>
              {table.getHeaderGroups().map((headerGroup) => (
                <tr key={headerGroup.id} className="z-10 text-left text-xs">
                  {headerGroup.headers.map((header) => {
                    return (
                      <th
                        key={header.id}
                        colSpan={header.colSpan}
                        style={{ width: header.getSize() }}
                        className={`border-b border-black/10 font-normal dark:border-white/10`}
                      >
                        {header.isPlaceholder ? null : (
                          <div
                            {...{
                              className: `p-2 ${
                                header.column.getCanSort()
                                  ? 'cursor-pointer select-none'
                                  : ''
                              } ${
                                header.column.id == 'earned' ||
                                header.column.id == 'lastActivity' ||
                                header.column.id == 'total'
                                  ? 'text-right'
                                  : ''
                              }`,
                              onClick: () => {
                                if (header.column.getCanSort()) {
                                  setSortingId(header.column.id)
                                }
                              },
                            }}
                          >
                            {flexRender(
                              header.column.columnDef.header,
                              header.getContext(),
                            )}
                            {{
                              asc: (
                                <ArrowUpIcon className="ml-0.5 inline w-3 text-black dark:text-white" />
                              ),
                              desc: (
                                <ArrowDownIcon className="ml-0.5 inline w-3 text-black dark:text-white" />
                              ),
                            }[header.column.getIsSorted() as string] ?? null}
                          </div>
                        )}
                      </th>
                    )
                  })}
                </tr>
              ))}
            </thead>
            <tbody className="">
              {table.getRowModel().rows.map((row, position) => {
                return (
                  <ContractRow
                    key={row.id}
                    enabled={hasScrolled || position < FIRST_ROWS}
                    onVisible={() => loadRow(row.original.account)}
                  >
                    {row.getVisibleCells().map((cell) => {
                      return (
                        <td
                          key={cell.id}
                          className="px-2 py-3.5"
                          style={{
                            width: cell.column.getSize(),
                          }}
                        >
                          {flexRender(
                            cell.column.columnDef.cell,
                            cell.getContext(),
                          )}
                        </td>
                      )
                    })}
                  </ContractRow>
                )
              })}
            </tbody>
            <tfoot className="sticky bottom-0 bg-white text-left text-xs drop-shadow-[0px_-1px_0px_rgba(0,0,0,0.1)] dark:bg-black dark:drop-shadow-[0px_-1px_0px_rgba(255,255,255,0.1)]">
              {table.getFooterGroups().map((footerGroup) => (
                <tr key={footerGroup.id}>
                  {footerGroup.headers.map((header) => (
                    <th key={header.id} className="p-2">
                      {header.isPlaceholder
                        ? null
                        : flexRender(
                            header.column.columnDef.footer,
                            header.getContext(),
                          )}
                    </th>
                  ))}
                </tr>
              ))}
            </tfoot>
          </table>
        )}
      </div>
    </div>
  )
}

interface ISortDropdownProps<T> {
  table: Table<T>
  setSorting: (sorting: SortingState) => void
  currentSort: ColumnSort
  setSortingId: (id: string) => void
}

const SortDropdown = <T,>({
  table,
  setSorting,
  currentSort,
  setSortingId,
}: ISortDropdownProps<T>): JSX.Element => {
  const setSortingDesc = (desc: boolean) => {
    if (currentSort) {
      setSorting([{ ...currentSort, desc }])
    }
  }

  return (
    <div className="flex items-center space-x-1">
      <div className="text-xs text-gray-500 dark:text-gray-400">Sort</div>
      <Listbox>
        {({ open }) => (
          <div className={`relative transition`}>
            <Listbox.Button
              className={`group flex items-center rounded p-1 pl-1.5 text-xs transition ${
                open
                  ? `bg-black/5 dark:bg-white/10`
                  : `hover:bg-black/5 dark:hover:bg-white/10`
              }`}
            >
              {(currentSort?.id &&
                table.getColumn(currentSort?.id)?.columnDef.header) ??
                'Select sort'}
              <ChevronDownIcon className="ml-0.5 w-3.5" />
            </Listbox.Button>
            <Listbox.Options className="absolute right-0 z-40 mt-0.5 w-32 overflow-hidden rounded bg-black py-1 text-xs text-white focus:outline-none md:shadow-lg dark:bg-[#000]">
              <div className="px-2 py-1 text-gray-400">Sort By</div>
              {table.getAllColumns().map((column) => {
                return (
                  <Listbox.Option key={column.id} value={column.id}>
                    <div
                      className="flex cursor-pointer justify-between px-2 py-1 hover:bg-blue-500"
                      onClick={() => {
                        if (currentSort?.id !== column.id) {
                          setSortingId(column.id)
                        }
                      }}
                      key={column.id}
                    >
                      {column.columnDef.header}
                      {column.id == currentSort?.id && (
                        <CheckIcon className="w-3.5 text-white" />
                      )}
                    </div>
                  </Listbox.Option>
                )
              })}
              <div className="px-2 py-1 text-gray-400">Order By</div>
              <Listbox.Option key={1} value={1}>
                <div
                  className="flex cursor-pointer items-center justify-between px-2 py-1 hover:bg-blue-500"
                  onClick={() => setSortingDesc(false)}
                >
                  <span>
                    <BarsArrowUpIcon className="mr-1 inline w-3" />
                    Increasing
                  </span>
                  {currentSort?.desc == false && (
                    <CheckIcon className="w-3.5" />
                  )}
                </div>
              </Listbox.Option>
              <Listbox.Option key={2} value={2}>
                <div
                  className="flex cursor-pointer items-center justify-between px-2 py-1 hover:bg-blue-500"
                  onClick={() => setSortingDesc(true)}
                >
                  <span>
                    <BarsArrowDownIcon className="mr-1 inline w-3" />
                    Decreasing
                  </span>
                  {currentSort?.desc == true && <CheckIcon className="w-3.5" />}
                </div>
              </Listbox.Option>
            </Listbox.Options>
          </div>
        )}
      </Listbox>
    </div>
  )
}

interface IPaginationProps<T> {
  table: Table<T>
  pageSize: number
}

const Pagination = <T,>({
  table,
  pageSize,
}: IPaginationProps<T>): JSX.Element => {
  const numRows = table.getFilteredRowModel().rows.length
  const pageIndex = table.getState().pagination.pageIndex

  const pageCountStart = pageIndex * pageSize + 1
  const pageCountEnd = Math.min((pageIndex + 1) * pageSize, numRows)
  const pageCountTotal = numRows
  return (
    <div className="flex items-center justify-end space-x-2 text-xs">
      <div className="flex">
        {pageCountStart}-{pageCountEnd} of {pageCountTotal}
      </div>
      <div className="flex items-center">
        <button
          className="px-1 disabled:cursor-not-allowed disabled:opacity-30"
          onClick={() => table.previousPage()}
          disabled={!table.getCanPreviousPage()}
        >
          <ChevronLeftIcon className="w-4" />
        </button>
        <button
          className="px-1 disabled:cursor-not-allowed disabled:opacity-30"
          onClick={() => table.nextPage()}
          disabled={!table.getCanNextPage()}
        >
          <ChevronRightIcon className="w-4" />
        </button>
      </div>
    </div>
  )
}

export default ContractsTable
