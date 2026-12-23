import React, { useState, useMemo } from 'react'

import { Dialog } from '@headlessui/react'
import { pick } from 'lodash'
import { AnimatePresence, motion } from 'motion/react'
import { zeroAddress } from 'viem'
import { mainnet } from 'viem/chains'

import Message from '~/components/Message'
import Modal from '~/components/Modal'
import RelatedAccountsTable from '~/components/RelatedAccountsTable'
import SplitsToggle from '~/components/SplitsToggle'
import TokenCheck from '~/components/account-detail/TokenCheck'
import BalanceCard from '~/components/contract-detail/BalanceCard'
import ContractDetailHeader from '~/components/contract-detail/ContractDetailHeader'
import MutabilityInfo from '~/components/contract-detail/MutabilityInfo'
import SplitControllerCard from '~/components/contract-detail/SplitControllerCard'
import CloneSplit from '~/components/contract-detail/SplitDetailView/CloneSplit'
import DistributionModal from '~/components/contract-detail/SplitDetailView/DistributionModal'
import SankeyRecipients, {
  seperateImportantRecipients,
  getSankeyContainerHeight,
} from '~/components/contract-detail/SplitDetailView/SankeyRecipients'
import CustomSplitIcon from '~/components/custom-icons/CustomSplitIcon'
import Button from '~/components/ui/button'
import useParseTokens from '~/hooks/useParseTokens'
import { useMultiTokenMetadata } from '~/hooks/useTokens'
import styles from '~/styles/components/contract-detail/SplitDetailView.module.scss'
import { ISplit, IAddress, IAccountType } from '~/types'
import { getUpstreamContracts } from '~/utils/account'
import { shouldDisplayTokenInBalances } from '~/utils/tokens'

const SplitDetailView = ({
  split,
  viewingAsAddress,
  recipientAccounts = [],
}: {
  split: ISplit
  viewingAsAddress?: IAddress
  recipientAccounts?: IAccountType[]
}) => {
  const { parseTokensToCurrency } = useParseTokens()

  const [isPlayingAnimation, setIsPlayingAnimation] = useState<boolean>(false)
  const [isShowingTotalDistributions, setIsShowingTotalDistributions] =
    useState<boolean>(false)
  const [isShowingUpstreamModal, setShowingUpstreamModal] =
    useState<boolean>(false)
  const [distributeTokenList, setDistributeTokenList] = useState<string[]>([])

  const { primaryRecipients, otherRecipientOwnership } =
    seperateImportantRecipients(split.recipients)

  const [selectedTokens, setSelectedTokens] = useState<string[]>([])

  const isSplitV2 = split.type === 'splitV2'
  const isSplitV2o1 = split.type === 'splitV2o1'
  const isInMainnet = split.chainId === mainnet.id
  const isImmutable = !split.liquidSplitId && split.controller === zeroAddress

  const shouldShowUSDTIncompatibilityWarning = isSplitV2 && isInMainnet
  const shouldShowUSDTIncompatibilityWarningV2o1 = isSplitV2o1 && isInMainnet

  const showUSDTIncompatibilityWarning =
    shouldShowUSDTIncompatibilityWarningV2o1 ||
    shouldShowUSDTIncompatibilityWarning

  // only attempt to show Sankey chart when the accounts hidden under
  // "view more" have under 25% ownership
  // this should be tweaked, including using conditions regarding
  // number of recipients.
  const disableSankeyChart = otherRecipientOwnership >= 250_000
  const tokenAddresses = useMemo(
    () => Object.keys(split.balances),
    [split.balances],
  )

  const tokenMetadataArray = useMultiTokenMetadata(
    tokenAddresses,
    split.chainId,
  )

  const displayableBalances = tokenMetadataArray.filter(
    (tokenMetadata) =>
      tokenMetadata &&
      shouldDisplayTokenInBalances(
        tokenMetadata.address,
        split.chainId,
        tokenMetadata,
      ),
  )
  const hasScrollableBalances = displayableBalances.length > 8
  const upstreamContractsAmount = useMemo(
    () => getUpstreamContracts(split).length,
    [split],
  )

  const totalBalance = useMemo(() => {
    const selectedBalances = selectedTokens.length
      ? pick(split.balances, selectedTokens)
      : split.balances

    return parseTokensToCurrency(selectedBalances, split.chainId)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selectedTokens, split.balances, split.chainId])

  return (
    <div className={styles.wrap}>
      {isShowingUpstreamModal && (
        <Modal
          onClose={() => {
            setShowingUpstreamModal(false)
          }}
        >
          <>
            <Dialog.Overlay className={'fixed inset-0 z-40'} />

            <div className={styles['upstream-accounts-modal-wrap']}>
              <div className="text-l">Upstream Contracts</div>
              <RelatedAccountsTable accounts={[split]} />
            </div>
          </>
        </Modal>
      )}

      <div className={styles['contract-type']}>
        <div className={styles['split-icon']}>
          <CustomSplitIcon />
        </div>
        Split Contract
      </div>
      <ContractDetailHeader
        split={split}
        isShowingTotalDistributions={isShowingTotalDistributions}
        toggleShowingTotalDistributions={() => {
          setIsShowingTotalDistributions(!isShowingTotalDistributions)
        }}
      />
      {showUSDTIncompatibilityWarning &&
        (isImmutable ? (
          <Message variant="danger" className="mb-4">
            <>USDT is incompatible with this Split.</>
          </Message>
        ) : (
          <Message variant="warning" className="mb-4">
            <>USDT is currently incompatible with this Split.</>
          </Message>
        ))}
      {split.recipientsUnknown && (
        <Message variant="warning" className="mb-4">
          <>
            The recipients of this Split could not be determined. It was created
            or last updated through another contract, and Splits v1 on Ethereum
            does not publish the recipients in that case. Distributing from here
            is turned off, because it needs the exact recipients.
          </>
        </Message>
      )}
      <div className={styles['controller-controls']}>
        <SplitControllerCard split={split} />
      </div>
      <div className={styles['contract-top-controls-mobile']}>
        <div className="text">
          <button
            className={styles['all-time-earnings-toggle']}
            onClick={() => {
              setIsShowingTotalDistributions(!isShowingTotalDistributions)
            }}
          >
            Show Total Distributions
            <SplitsToggle
              isEnabled={isShowingTotalDistributions}
              setValue={() => {}}
              wrapperComponent="div"
            />
          </button>
        </div>
      </div>
      <div className={styles['contract-action-section']}>
        <div
          className={styles['contract-action-left']}
          style={{
            height: `${
              hasScrollableBalances
                ? 38
                : getSankeyContainerHeight(primaryRecipients.length)
            }rem`,
            justifyContent:
              !hasScrollableBalances && !disableSankeyChart
                ? 'center'
                : 'flex-start',
          }}
        >
          <div>
            <AnimatePresence mode="wait" initial={false}>
              {isShowingTotalDistributions ? (
                <motion.div
                  key="balance"
                  initial={{ opacity: 0, y: 10 }}
                  animate={{ opacity: 1, y: 0 }}
                  exit={{ opacity: 0, y: 10 }}
                >
                  <BalanceCard
                    balances={split.distributions}
                    splitAddress={split.address}
                    ownerAddress={split.controller}
                    distributionsPaused={split.distributionsPaused}
                    chainId={split.chainId}
                    isEarnings
                    splitType={split.type}
                    totalOwnership={split.totalOwnership}
                  />
                </motion.div>
              ) : (
                <motion.div
                  key="distributions"
                  initial={{ opacity: 0, y: -10 }}
                  animate={{ opacity: 1, y: 0 }}
                  exit={{ opacity: 0, y: -10 }}
                >
                  <div className="relative">
                    <BalanceCard
                      balances={split.balances}
                      splitAddress={split.address}
                      ownerAddress={split.controller}
                      distributionsPaused={split.distributionsPaused}
                      chainId={split.chainId}
                      distributorFee={split.distributorFee}
                      selectedTokens={selectedTokens}
                      setSelectedTokens={setSelectedTokens}
                      onHoverCTAStart={() => {
                        setIsPlayingAnimation(true)
                      }}
                      onHoverCTAEnd={() => {
                        setIsPlayingAnimation(false)
                      }}
                      onCTAClick={(distributionTokens) => {
                        setDistributeTokenList(distributionTokens)
                      }}
                      splitType={split.type}
                      totalOwnership={split.totalOwnership}
                      distributeDisabledReason={
                        split.recipientsUnknown
                          ? 'The recipients of this Split are unknown'
                          : undefined
                      }
                    />
                    <div className="mt-4">
                      <TokenCheck account={split} />
                    </div>
                    <div className={styles['contract-action-left-info']}>
                      <MutabilityInfo split={split} />
                    </div>
                  </div>
                </motion.div>
              )}
            </AnimatePresence>
          </div>
        </div>
        <SankeyRecipients
          split={split}
          isPlayingAnimation={isPlayingAnimation}
          viewingAsAddress={viewingAsAddress}
          isShowingTotalDistributions={isShowingTotalDistributions}
          recipientAccounts={recipientAccounts}
          totalBalance={totalBalance}
          disableSankeyChart={disableSankeyChart}
        />
      </div>
      <div className={styles['contract-controls-secondary']}>
        <div>
          <Button
            size="xs"
            variant="tertiary"
            rounded
            onClick={() => {
              setShowingUpstreamModal(true)
            }}
          >
            View Upstream Contracts ({`${upstreamContractsAmount}`})
          </Button>
        </div>
        <div className={styles['contract-controls-secondary-right']}>
          <CloneSplit split={split} viewingAsAddress={viewingAsAddress} />
        </div>
      </div>

      {!!distributeTokenList.length && (
        <DistributionModal
          split={split}
          tokenIds={distributeTokenList}
          onClose={() => {
            setDistributeTokenList([])
          }}
        />
      )}
    </div>
  )
}

export default SplitDetailView
