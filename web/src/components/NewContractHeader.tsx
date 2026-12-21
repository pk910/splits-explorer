import React from 'react'

import { ArrowLeftIcon } from '@heroicons/react/20/solid'
import { useSearchParams } from 'next/navigation'
import { useRouter } from 'next/navigation'
import { mainnet } from 'viem/chains'

import ChainLogo from '~/components/ChainLogo'
import Link from '~/components/Link'
import Button from '~/components/ui/button'
import { CHAIN_INFO } from '~/constants/chains'
import { useAppSelector } from '~/hooks/redux'
import { selectWeb3Chain } from '~/store/splitsSlice'

function NewContractHeader({
  type,
  description,
}: {
  type: string
  description: JSX.Element
}): JSX.Element {
  const chain = useAppSelector(selectWeb3Chain)
  const chainId = chain ? chain.id : mainnet.id

  const searchParams = useSearchParams()

  const routerAddresses = searchParams?.get('addresses')
  const routerAllocations = searchParams?.get('allocations')
  const routerDistributorFee = searchParams?.get('distributorFee')
  const routerController = searchParams?.get('controller')
  const routerSponsor = searchParams?.get('sponsor')

  const isDuplicating =
    !!routerAddresses &&
    !!routerAllocations &&
    !!routerDistributorFee &&
    !!routerController &&
    !!routerSponsor

  const router = useRouter()

  return (
    <div className="space-y-6 text-xs lg:text-sm">
      <div className="-ml-3 inline-block">
        <Link path={isDuplicating ? undefined : '/new'}>
          <Button
            variant="tertiary"
            size="xs"
            rounded
            asChild
            onClick={isDuplicating ? router.back : undefined}
            prefix={<ArrowLeftIcon />}
          >
            <div>Back</div>
          </Button>
        </Link>
      </div>

      <div className="flex items-center space-x-3">
        <ChainLogo chainId={chainId} size="lg" />
        <div className="text-xl font-medium">
          New {type} on {CHAIN_INFO[chainId].label}
        </div>
      </div>
      <div className="text-sm">{description}</div>
    </div>
  )
}

export default NewContractHeader
