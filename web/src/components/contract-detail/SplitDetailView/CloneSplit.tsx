import React from 'react'

import { mkConfig, generateCsv, download } from 'export-to-csv'
import { ChevronDown, DownloadIcon } from 'lucide-react'

import ChainLogo from '~/components/ChainLogo'
import Link from '~/components/Link'
import LoadingSpinner from '~/components/LoadingSpinner'
import { seperateImportantRecipients } from '~/components/contract-detail/SplitDetailView/SankeyRecipients'
import Button from '~/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '~/components/ui/dropdown-menu'
import { CHAIN_INFO } from '~/constants/chains'
import { useLookupSplitV2Clonable } from '~/hooks/useSplitAction'
import { useAllChainIds } from '~/hooks/utils'
import { ISplit, IAddress } from '~/types'
import { getSplitRouterParams } from '~/utils/splits'

const CloneSplit = ({
  split,
  viewingAsAddress,
}: {
  split: ISplit
  viewingAsAddress?: IAddress
}) => {
  const { sortedRecipients } = seperateImportantRecipients(split.recipients)

  const csvData = sortedRecipients.map((recipient) => {
    const ownershipPercent = (100 * recipient.ownership) / split.totalOwnership
    return { address: recipient.address, ownershipPercent }
  })
  const handleDownloadCSV = () => {
    const csvConfig = mkConfig({
      showColumnHeaders: false, // disallow headers for now
      useKeysAsHeaders: true,
      filename: `0xSplits--recipient-export--${split.address}--network_${split.chainId}.csv`,
    })
    const csv = generateCsv(csvConfig)(csvData)
    download(csvConfig)(csv)
  }

  return (
    <DropdownMenu>
      <DropdownMenuTrigger>
        <Button rounded size="xs" variant="tertiary" suffix={<ChevronDown />}>
          Clone contract
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent
        className={`z-40 w-48 max-w-xs overflow-clip rounded-lg border border-gray-200 bg-white text-sm focus:outline-none md:w-56 md:shadow-lg dark:border-gray-700 dark:bg-black`}
      >
        {/* Mounted when the menu opens, so the lookup on other chains is
            made then and not with the page. */}
        <CloneTargets split={split} viewingAsAddress={viewingAsAddress} />
        <DropdownMenuSeparator />
        <DropdownMenuItem
          onClick={handleDownloadCSV}
          className="space-x-2 py-2"
        >
          <DownloadIcon className="h-4 w-4" />
          <div className="text-xs">Download CSV</div>
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

// The chains the split can be cloned to. Whether it already exists there is
// looked up when this is shown, that is, when the visitor opens the menu.
const CloneTargets = ({
  split,
  viewingAsAddress,
}: {
  split: ISplit
  viewingAsAddress?: IAddress
}) => {
  const allChainIds = useAllChainIds()

  const {
    isLoading,
    isClonable,
    isClonableOutsideApp,
    reason,
    deployedChainIds,
  } = useLookupSplitV2Clonable(
    split,
    allChainIds.filter((chainId) => chainId !== split.chainId),
    split.chainId,
  )

  return (
    <>
      {isLoading ? (
        <div className="flex justify-center p-2">
          <LoadingSpinner />
        </div>
      ) : isClonable ? (
        allChainIds
          .filter((chainId) => chainId !== split.chainId)
          .map((chainId, index) => {
            const isAlreadyDeployed = deployedChainIds?.includes(chainId)
            const dropdownItem = (
              <DropdownMenuItem
                className="space-x-2 py-2"
                disabled={isAlreadyDeployed}
                tooltip={
                  isAlreadyDeployed
                    ? 'Already deployed on this chain'
                    : undefined
                }
              >
                <div className="shrink-0">
                  <ChainLogo chainId={chainId} size="md" />
                </div>
                <div className="w-full truncate text-xs">
                  {CHAIN_INFO[chainId].label}
                </div>
              </DropdownMenuItem>
            )
            if (isAlreadyDeployed) {
              return dropdownItem
            }
            return (
              <Link
                key={index}
                path={`/new/split?${getSplitRouterParams(
                  split,
                  viewingAsAddress,
                )}&chainId=${chainId}`}
                newTab
              >
                {dropdownItem}
              </Link>
            )
          })
      ) : (
        <DropdownMenuItem className="cursor-default py-2 hover:bg-white dark:hover:bg-black">
          <div className="text-xs text-gray-400">
            This Split cannot be cloned
            {!isClonableOutsideApp ? ' within the app' : ''} because {reason}.
          </div>
        </DropdownMenuItem>
      )}
    </>
  )
}

export default CloneSplit
