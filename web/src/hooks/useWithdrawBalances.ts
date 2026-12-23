import { useCallback, useState, useEffect } from 'react'

import { SplitsClient } from '@0xsplits/splits-sdk'
import { Dictionary, isEqual, mergeWith, uniqWith, uniq } from 'lodash'
import { toast } from 'sonner'
import { zeroAddress } from 'viem'
import { mainnet } from 'viem/chains'
import { useWalletClient } from 'wagmi'

import { WITHDRAW_GUIDE_URL } from '~/components/SnapshotNotice'
import { SupportedChainId } from '~/constants/chains'
import { MIN_TOKEN_BALANCE } from '~/constants/splits'
import { useAppSelector } from '~/hooks/redux'
import { useEventHandlers } from '~/hooks/useEventHandler'
import { useGasPrice } from '~/hooks/useGasPrice'
import { useDistributeFundsCallData as useDistributeLiquidSplitCallData } from '~/hooks/useLiquidSplitActions'
import { useMulticall } from '~/hooks/useMulticall'
import {
  useDistributeFundsCallData,
  useDistributeFundsV2CallData,
  useDistributeV2Funds,
  useWarehouseWithdrawFunds,
  useWithdrawFunds,
} from '~/hooks/useSplitAction'
import {
  selectWeb3ConnectedAddress,
  selectWeb3ConnectedChain,
  selectWeb3SplitsClient,
} from '~/store/splitsSlice'
import { DistributeDirection, IAddress } from '~/types'
import { customStringify } from '~/utils'

export const useWithdrawBalances = (
  chainId: SupportedChainId | undefined,
): {
  withdrawBalances: (onClose: () => void) => void
  isProcessing: boolean
  gasEstimate: bigint | undefined
  hasWithdraws: boolean
  // The selection takes several calls, one of them a withdrawal from the
  // warehouse: the calls go out together through another contract.
  isBatchedWarehouseWithdraw: boolean
  distributions: string[][]
  selectedUpstreamAccountBalances: {
    [account: string]: {
      [upstreamAccount: string]: {
        type: string
        tokens: { [token: string]: boolean }
      }
    }
  }
  selectedUpstreamAccountBalancesV2Pull: {
    [account: string]: {
      [upstreamAccount: string]: {
        type: string
        tokens: { [token: string]: boolean }
      }
    }
  }
  selectedUpstreamAccountBalancesV2Push: {
    [account: string]: {
      [upstreamAccount: string]: {
        type: string
        tokens: { [token: string]: boolean }
      }
    }
  }
  selectedUserBalances: {
    [account: string]: { [token: string]: boolean }
  }
  selectedWarehouseUserBalances: {
    [account: string]: { [token: string]: boolean }
  }
  addPendingBalance: (
    accountAddress: string,
    upstreamAddress: string,
    type: string,
    token: string,
    distributeDirection: DistributeDirection,
  ) => void
  addWithdraw: (accountAddress: string, token: string) => void
  addWarehouseWithdraw: (accountAddress: string, token: string) => void
} => {
  const splitsClient = useAppSelector(selectWeb3SplitsClient)
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)
  const connectedChain = useAppSelector(selectWeb3ConnectedChain)
  const isChainMismatch = connectedChain && connectedChain.id !== chainId

  const {
    runMulticall,
    isProcessing: isProcessingMulticall,
    runMulticallGasEstimate,
  } = useMulticall()
  const {
    handleWithdrawal,
    handleWarehouseWithdrawal,
    handleDistributeTokenV2,
    handleDistributeToken,
  } = useEventHandlers()

  const [gasEstimate, setGasEstimate] = useState<bigint>()

  const {
    withdrawFundsCallData,
    withdrawFunds,
    isProcessing: isWithdrawingFunds,
  } = useWithdrawFunds()

  const {
    warehouseWithdrawFundsCallData,
    warehouseWithdrawFunds,
    isProcessing: isWarehouseWithdrawingFunds,
  } = useWarehouseWithdrawFunds()

  const { distributeFundsCallData } = useDistributeFundsCallData()
  const { distributeFundsCallData: distributeFundsV2CallData } =
    useDistributeFundsV2CallData()
  const { distributeFunds: distributeFundsV2 } = useDistributeV2Funds()

  const { distributeFundsCallData: distributeLiquidSplitCallData } =
    useDistributeLiquidSplitCallData()

  const [selectedUserBalances, setSelectedUserBalances] = useState<{
    [account: string]: { [token: string]: boolean }
  }>({})

  const [selectedUserWarehouseBalances, setSelectedUserWarehouseBalances] =
    useState<{
      [account: string]: { [token: string]: boolean }
    }>({})

  const { data: walletClient } = useWalletClient()

  const [selectedUpstreamAccountBalances, setSelectedUpstreamAccountBalances] =
    useState<{
      [account: string]: {
        [upstreamAccount: string]: {
          type: string
          tokens: { [token: string]: boolean }
        }
      }
    }>({})

  const [
    selectedUpstreamAccountBalancesV2Pull,
    setSelectedUpstreamAccountBalancesV2Pull,
  ] = useState<{
    [account: string]: {
      [upstreamAccount: string]: {
        type: string
        tokens: { [token: string]: boolean }
      }
    }
  }>({})

  const [
    selectedUpstreamAccountBalancesV2Push,
    setSelectedUpstreamAccountBalancesV2Push,
  ] = useState<{
    [account: string]: {
      [upstreamAccount: string]: {
        type: string
        tokens: { [token: string]: boolean }
      }
    }
  }>({})

  // Clear selected balances when chain changes
  useEffect(() => {
    setSelectedUpstreamAccountBalances({})
    setSelectedUpstreamAccountBalancesV2Pull({})
    setSelectedUpstreamAccountBalancesV2Push({})
    setSelectedUserBalances({})
    setSelectedUserWarehouseBalances({})
  }, [chainId])

  const distributions = Object.values(selectedUpstreamAccountBalances).flatMap(
    (upstreamAccount) =>
      Object.entries(upstreamAccount).flatMap(([address, { tokens, type }]) =>
        Object.entries(tokens)
          .filter(([, selected]) => selected)
          .map(([token]) => [address, token, type]),
      ),
  )

  distributions.push(
    ...Object.values(selectedUpstreamAccountBalancesV2Pull).flatMap(
      (upstreamAccount) =>
        Object.entries(upstreamAccount).flatMap(([address, { tokens, type }]) =>
          Object.entries(tokens)
            .filter(([, selected]) => selected)
            .map(([token]) => [address, token, type]),
        ),
    ),
  )

  distributions.push(
    ...Object.values(selectedUpstreamAccountBalancesV2Push).flatMap(
      (upstreamAccount) =>
        Object.entries(upstreamAccount).flatMap(([address, { tokens, type }]) =>
          Object.entries(tokens)
            .filter(([, selected]) => selected)
            .map(([token]) => [address, token, type]),
        ),
    ),
  )

  const upstreamBalanceWithdraws = Object.entries(
    selectedUpstreamAccountBalances,
  ).flatMap(([account, address]) =>
    Object.values(address).flatMap((upstreamAccount) => {
      return Object.entries(upstreamAccount.tokens)
        .filter(([, selected]) => selected)
        .map(([token]) => [account, token])
    }),
  )

  const upstreamV2BalanceWithdraws = Object.entries(
    selectedUpstreamAccountBalancesV2Pull,
  ).flatMap(([account, address]) =>
    Object.values(address).flatMap((upstreamAccount) => {
      return Object.entries(upstreamAccount.tokens)
        .filter(([, selected]) => selected)
        .map(([token]) => [account, token])
    }),
  )

  const userWithdraws = Object.entries(selectedUserBalances).flatMap(
    ([account, tokens]) =>
      Object.entries(tokens)
        .filter(([, selected]) => selected)
        .map(([token]) => [account, token]),
  )

  const userWarehouseWithdraws = Object.entries(
    selectedUserWarehouseBalances,
  ).flatMap(([account, tokens]) =>
    Object.entries(tokens)
      .filter(([, selected]) => selected)
      .map(([token]) => [account, token]),
  )

  const withdraws = uniqWith(
    [...upstreamBalanceWithdraws, ...userWithdraws],
    isEqual,
  ).reduce(
    (acc, [address, token]) => ({
      ...acc,
      [address]: [...(acc[address] ?? []), token],
    }),
    {} as Dictionary<string[]>,
  )
  const warehouseWithdraws = uniqWith(
    [...upstreamV2BalanceWithdraws, ...userWarehouseWithdraws],
    isEqual,
  ).reduce(
    (acc, [address, token]) => ({
      ...acc,
      [address]: [...(acc[address] ?? []), token],
    }),
    {} as Dictionary<string[]>,
  )

  const warehouseCalls = Object.values(warehouseWithdraws).reduce(
    (sum, tokens) => sum + tokens.length,
    0,
  )

  const distributionsString = customStringify(distributions)
  const withdrawsString = customStringify(withdraws)
  const warehouseWithdrawsString = customStringify(warehouseWithdraws)

  const getMulticallActions = useCallback(async () => {
    const multicallActions = []

    const distributeActions = await Promise.all(
      distributions.map(([upstreamAccount, token, type]) =>
        type === 'liquidSplit'
          ? distributeLiquidSplitCallData(upstreamAccount, token)
          : type === 'split'
            ? distributeFundsCallData(upstreamAccount, token)
            : distributeFundsV2CallData(upstreamAccount, token),
      ),
    )

    multicallActions.push(...distributeActions)

    const withdrawActions = await Promise.all(
      Object.entries(withdraws).map(([address, tokenIds]) =>
        withdrawFundsCallData(address, tokenIds),
      ),
    )

    const warehouseWithdrawActions = await Promise.all(
      Object.entries(warehouseWithdraws).flatMap(([address, tokenIds]) =>
        tokenIds.map((token) => warehouseWithdrawFundsCallData(address, token)),
      ),
    )

    multicallActions.push(...warehouseWithdrawActions)
    multicallActions.push(...withdrawActions)
    return multicallActions
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [distributionsString, withdrawsString, warehouseWithdrawsString])

  // The gas price is only for the fee of what is selected: nothing is
  // asked for while nothing is.
  const hasSelection =
    Object.keys(withdraws).length > 0 ||
    Object.keys(warehouseWithdraws).length > 0 ||
    distributions.length > 0
  const { gasPrice } = useGasPrice(
    chainId ?? (mainnet.id as SupportedChainId),
    hasSelection,
  )

  const updateGasEstimate = useCallback(async () => {
    if (!walletClient || !chainId || isChainMismatch || !gasPrice) {
      setGasEstimate(undefined)
      return
    }

    const multicallActions = await getMulticallActions()
    if (multicallActions.length) {
      try {
        const gasEstimate = await runMulticallGasEstimate(multicallActions)
        if (gasEstimate) {
          setGasEstimate(gasEstimate * gasPrice) // NOTE: multicall gas estimate consistently underestimates
        }
      } catch {
        setGasEstimate(undefined)
        toast.error('Error estimating gas')
      }
    } else {
      setGasEstimate(undefined)
    }
  }, [
    walletClient,
    chainId,
    isChainMismatch,
    gasPrice,
    getMulticallActions,
    runMulticallGasEstimate,
  ])

  useEffect(() => {
    updateGasEstimate()
  }, [updateGasEstimate])

  const withdrawBalances = useCallback(
    async (onClose: () => void) => {
      if (!connectedAddress || !walletClient) {
        toast.error('Please connect your wallet')
        return
      }

      const noActions =
        Object.keys(withdraws).length === 0 &&
        Object.keys(warehouseWithdraws).length === 0 &&
        distributions.length === 0

      if (noActions) {
        return toast.error('Please select balances to withdraw')
      }

      if (distributions.length === 0) {
        // If no distributions, verify onchain balance exists before doing the withdraw.
        // The indexed data lags the chain and can show balances that were
        // withdrawn in the meantime.
        const userToTokensMap = mergeWith(
          {},
          withdraws,
          warehouseWithdraws,
          (o, s) => uniq([...(o ?? []), ...(s ?? [])]),
        ) as Dictionary<IAddress[]>

        const canWithdraw = await hasOnchainBalances(
          splitsClient,
          userToTokensMap,
        )

        if (!canWithdraw) {
          return toast.error(
            'These balances may have been withdrawn since they were indexed. Check them with the withdraw guide.',
            {
              action: {
                label: 'Withdraw guide',
                onClick: () => window.open(WITHDRAW_GUIDE_URL, '_blank'),
              },
            },
          )
        }
      }

      const singleSplitMainWithdraw =
        Object.keys(withdraws).length === 1 &&
        Object.keys(warehouseWithdraws).length === 0 &&
        distributions.length === 0

      const singleWarehouseWithdraw =
        Object.keys(warehouseWithdraws).length === 1 &&
        Object.values(warehouseWithdraws)[0].length === 1 &&
        Object.keys(withdraws).length === 0 &&
        distributions.length === 0

      const singleDistribution =
        distributions.length === 1 &&
        Object.keys(withdraws).length === 0 &&
        Object.keys(warehouseWithdraws).length === 0

      if (singleSplitMainWithdraw) {
        const [address, tokenIds] = Object.entries(withdraws)[0]
        await withdrawFunds(address, tokenIds)
        setSelectedUserBalances({})
        setSelectedUpstreamAccountBalances({})
        setSelectedUpstreamAccountBalancesV2Pull({})
        setSelectedUpstreamAccountBalancesV2Push({})
        setSelectedUserWarehouseBalances({})
      } else if (singleWarehouseWithdraw) {
        const [address, tokenIds] = Object.entries(warehouseWithdraws)[0]
        await warehouseWithdrawFunds(address, tokenIds[0])
        setSelectedUserBalances({})
        setSelectedUpstreamAccountBalances({})
        setSelectedUpstreamAccountBalancesV2Pull({})
        setSelectedUpstreamAccountBalancesV2Push({})
        setSelectedUserWarehouseBalances({})
      } else if (singleDistribution) {
        const [address, token] = distributions[0]
        distributeFundsV2(address, token)
        setSelectedUserBalances({})
        setSelectedUpstreamAccountBalances({})
        setSelectedUpstreamAccountBalancesV2Pull({})
        setSelectedUpstreamAccountBalancesV2Push({})
        setSelectedUserWarehouseBalances({})
      } else {
        const multicallActions = await getMulticallActions()
        runMulticall(multicallActions, 'Withdrawal', (events) => {
          onClose()
          handleDistributeToken(events ?? [], connectedChain?.id)
          handleWithdrawal(events ?? [], connectedChain?.id)
          handleWarehouseWithdrawal(events ?? [], connectedChain?.id)
          handleDistributeTokenV2(events ?? [], connectedChain?.id)
          setSelectedUserBalances({})
          setSelectedUpstreamAccountBalances({})
          setSelectedUpstreamAccountBalancesV2Pull({})
          setSelectedUpstreamAccountBalancesV2Push({})
        })
      }
    },
    [
      walletClient,
      connectedAddress,
      withdraws,
      distributions,
      withdrawFunds,
      getMulticallActions,
      runMulticall,
      handleDistributeToken,
      handleWithdrawal,
      warehouseWithdraws,
      handleWarehouseWithdrawal,
      warehouseWithdrawFunds,
      handleDistributeTokenV2,
      distributeFundsV2,
      connectedChain,
      splitsClient,
    ],
  )

  const addPendingBalance = (
    accountAddress: string,
    upstreamAddress: string,
    type: string,
    token: string,
    distributeDirection: DistributeDirection,
  ) => {
    const setter =
      type === 'split'
        ? setSelectedUpstreamAccountBalances
        : distributeDirection === DistributeDirection.Pull
          ? setSelectedUpstreamAccountBalancesV2Pull
          : setSelectedUpstreamAccountBalancesV2Push
    setter((prev) => {
      const prevSelectedBalances = prev[accountAddress]?.[upstreamAddress] ?? {
        tokens: [],
      }
      return {
        ...prev,
        [accountAddress]: {
          ...prev[accountAddress],
          [upstreamAddress]: {
            ...prevSelectedBalances,
            type,
            tokens: {
              ...prevSelectedBalances.tokens,
              [token]: !prevSelectedBalances.tokens[token],
            },
          },
        },
      }
    })
  }

  const addWithdraw = (accountAddress: string, token: string) => {
    setSelectedUserBalances((prev) => {
      const prevSelectedBalances = prev[accountAddress] ?? {}
      return {
        ...prev,
        [accountAddress]: {
          ...prevSelectedBalances,
          [token]: !prevSelectedBalances[token],
        },
      }
    })
  }

  const addWarehouseWithdraw = (accountAddress: string, token: string) => {
    setSelectedUserWarehouseBalances((prev) => {
      const prevSelectedBalances = prev[accountAddress] ?? {}
      return {
        ...prev,
        [accountAddress]: {
          ...prevSelectedBalances,
          [token]: !prevSelectedBalances[token],
        },
      }
    })
  }

  return {
    withdrawBalances,
    isProcessing:
      isProcessingMulticall ||
      isWithdrawingFunds ||
      isWarehouseWithdrawingFunds,
    gasEstimate,
    isBatchedWarehouseWithdraw:
      warehouseCalls > 0 &&
      warehouseCalls + Object.keys(withdraws).length + distributions.length > 1,
    hasWithdraws:
      Object.keys(withdraws).length > 0 ||
      Object.keys(warehouseWithdraws).length > 0 ||
      Object.values(selectedUpstreamAccountBalancesV2Push).some((account) =>
        Object.values(account).some((upstreamAccount) =>
          Object.values(upstreamAccount.tokens).includes(true),
        ),
      ),
    distributions: distributions,
    selectedUpstreamAccountBalances,
    selectedUpstreamAccountBalancesV2Pull,
    selectedUpstreamAccountBalancesV2Push,
    selectedUserBalances,
    selectedWarehouseUserBalances: selectedUserWarehouseBalances,
    addPendingBalance,
    addWithdraw,
    addWarehouseWithdraw,
  }
}

const hasOnchainBalances: (
  arg0: SplitsClient | undefined,
  arg1: Dictionary<IAddress[]>,
) => Promise<boolean> = async (splitsClient, userToTokensMap) => {
  if (!splitsClient) return true

  const userAddresses = Object.keys(userToTokensMap) as IAddress[]

  const [warehouseBalancesPerUserList, splitMainBalancesPerUserList] =
    await Promise.all([
      Promise.all(
        userAddresses.map(async (userAddress) => {
          const tokenAddresses = userToTokensMap[userAddress]
          const warehouseBalances = await Promise.all(
            tokenAddresses.map(async (tokenAddress) => {
              if (tokenAddress === zeroAddress) {
                // splits warehouse uses this address for native token, not the zero address
                tokenAddress = '0xEeeeeEeeeEeEeeEeEeEeeEEEeeeeEeeeeeeeEEeE'
              }

              const warehouseBalance = await splitsClient.warehouse.balanceOf({
                ownerAddress: userAddress,
                tokenAddress,
              })
              return {
                [tokenAddress]: warehouseBalance.balance,
              }
            }),
          )
          return {
            [userAddress]: Object.assign(
              {},
              ...warehouseBalances,
            ) as Dictionary<bigint>,
          }
        }),
      ),
      Promise.all(
        userAddresses.map(async (userAddress) => {
          const tokenAddresses = userToTokensMap[userAddress]
          const splitMainBalances = await Promise.all(
            tokenAddresses.map(async (tokenAddress) => {
              const splitMainBalance =
                await splitsClient.splitV1.getSplitBalance({
                  splitAddress: userAddress,
                  token: tokenAddress,
                })
              return {
                [tokenAddress]: splitMainBalance.balance,
              }
            }),
          )
          return {
            [userAddress]: Object.assign(
              {},
              ...splitMainBalances,
            ) as Dictionary<bigint>,
          }
        }),
      ),
    ])

  // Return true if any bigint is greater than MIN_TOKEN_BALANCE
  return (
    warehouseBalancesPerUserList.some((userBalances) =>
      Object.values(userBalances).some((balance) =>
        Object.values(balance).some((b) => b > MIN_TOKEN_BALANCE),
      ),
    ) ||
    splitMainBalancesPerUserList.some((userBalances) =>
      Object.values(userBalances).some((balance) =>
        Object.values(balance).some((b) => b > MIN_TOKEN_BALANCE),
      ),
    )
  )
}
