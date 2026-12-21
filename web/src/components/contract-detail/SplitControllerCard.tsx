import React from 'react'

import Link from '~/components/Link'
import Message from '~/components/Message'
import Button from '~/components/ui/button'
import { ADDRESS_ZERO } from '~/constants/addresses'
import { useAppSelector } from '~/hooks/redux'
import { useDisplayName } from '~/hooks/useENS'
import { useTransferSplit } from '~/hooks/useSplitAction'
import { selectWeb3ConnectedAddress } from '~/store/splitsSlice'
import { ISplit } from '~/types'

const SplitControllerCard = ({ split }: { split: ISplit }) => {
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)

  const { cancelTransferSplit, acceptTransferSplit, isAcceptingTransfer } =
    useTransferSplit()

  const splitController = useDisplayName(split.controller, split.chainId)
  const newPotentialSplitController = useDisplayName(
    split.newPotentialController,
    split.chainId,
  )

  return (
    <div>
      {split.controller === connectedAddress &&
        (split.newPotentialController === ADDRESS_ZERO ? (
          <Message
            className="mb-4 items-center"
            action={
              <>
                <Link path={`/accounts/${split.address}/edit`}>
                  <Button variant="secondaryAction" size="sm" asChild>
                    Edit Split
                  </Button>
                </Link>
                <Link path={`/accounts/${split.address}/transfer`}>
                  <Button variant="secondaryAction" size="sm" asChild>
                    Transfer Control
                  </Button>
                </Link>
              </>
            }
          >
            <div className="w-full items-center space-y-3 md:flex md:justify-between md:space-y-0">
              <p>You control this Split</p>
            </div>
          </Message>
        ) : (
          <Message className="mb-4">
            <div className="items-center space-y-3 md:flex md:justify-between md:space-y-0">
              <p>
                <span className="font-semibold">Transfer in progress: </span>
                Waiting for{' '}
                <Link
                  path={`/accounts/${split.newPotentialController}`}
                  className={
                    'cursor-pointer underline transition hover:opacity-75 focus:outline-none'
                  }
                >
                  {newPotentialSplitController}
                </Link>{' '}
                to accept control.
              </p>
              <Button
                variant="secondaryAction"
                size="sm"
                onClick={() => cancelTransferSplit(split.address)}
              >
                Cancel Transfer
              </Button>
            </div>
          </Message>
        ))}
      {split.newPotentialController === connectedAddress && (
        <Message className="mb-4">
          <div className="items-center space-y-3 md:flex md:justify-between md:space-y-0">
            <p>
              <Link path={`/accounts/${split.controller}`}>
                <a
                  className={
                    'cursor-pointer underline transition hover:opacity-75 focus:outline-none'
                  }
                >
                  {splitController}
                </a>
              </Link>{' '}
              has transferred control to you
            </p>
            <Button
              variant="secondaryAction"
              size="sm"
              isLoading={isAcceptingTransfer}
              onClick={() => acceptTransferSplit(split.address)}
            >
              Accept Control
            </Button>
          </div>
        </Message>
      )}
    </div>
  )
}

export default SplitControllerCard
