import React, { useState } from 'react'

import { ChevronDownIcon } from '@heroicons/react/20/solid'
import { sortBy } from 'lodash'
import Image from 'next/image'
import {
  Control,
  FieldValues,
  Path,
  UseFormSetError,
  UseFormSetValue,
  useWatch,
} from 'react-hook-form'

import Link from '~/components/Link'
import SplitsAvatar from '~/components/SplitsAvatar'
import TokenLogo, { TokenWithoutMetadata } from '~/components/TokenLogo'
import { InformationLinkTooltip } from '~/components/Tooltip'
import AddressSelectInput from '~/components/inputs/AddressSelectInput'
import InputRow from '~/components/inputs/InputRow'
import NumberSelectInput from '~/components/inputs/NumberSelectInput'
import { getValidateTokenFunc } from '~/components/inputs/custom/TokenInput'
import { getSplitsUniV3OracleAddress } from '~/constants/addresses'
import { PERCENTAGE_SCALE } from '~/constants/splits'
import { useAppSelector } from '~/hooks/redux'
import { useTokenMetadata } from '~/hooks/useTokens'
import { selectWeb3Chain } from '~/store/splitsSlice'
import { IAddress, ISwapper } from '~/types'
import { getExplorerAddressLink } from '~/utils/addresses'
import { displayPercentage } from '~/utils/display'
import {
  DEFAULT_SCALED_OFFER_FACTOR,
  FALLBACK_DEFAULT_SCALED_OFFER_FACTOR,
  SCALED_FACTOR_OPTIONS,
} from '~/utils/swapper'
import { getPopularTokens } from '~/utils/tokens'

const SPLITS_UNI_V3_ORACLE_NAME = 'Splits UniV3Oracle'

export const OracleRowDisplay = ({
  address,
}: {
  address: IAddress
}): JSX.Element => {
  const chain = useAppSelector(selectWeb3Chain)
  const oracleName =
    address === getSplitsUniV3OracleAddress(chain?.id ?? 1)
      ? SPLITS_UNI_V3_ORACLE_NAME
      : 'Unknown Oracle'
  const oracleLink = getExplorerAddressLink(address, chain)
  return (
    <RowItem
      label="Oracle"
      value={
        <div className="flex items-center justify-between">
          <div className="flex items-center space-x-2">
            <SplitsAvatar address={address} size={22} />
            <Link
              path={oracleLink ?? ''}
              newTab
              className="flex items-center transition hover:underline"
            >
              {oracleName}
            </Link>
            <InformationLinkTooltip
              tooltipContent={'Oracle docs'}
              linkHref="https://github.com/0xSplits/protocol"
              iconSize="3.5"
            />
          </div>
        </div>
      }
    />
  )
}

// Says under a form that creates a contract which oracle names the prices
// of its swaps.
export const OracleNote = ({ oracle }: { oracle: string }): JSX.Element => {
  const chain = useAppSelector(selectWeb3Chain)
  const isSplitsOracle = oracle === getSplitsUniV3OracleAddress(chain?.id ?? 1)
  return (
    <div className="break-words px-3 text-xs text-gray-500">
      Prices for the swaps come from{' '}
      {isSplitsOracle
        ? `the ${SPLITS_UNI_V3_ORACLE_NAME} of the network`
        : 'the oracle entered below'}
      , <span className="font-mono">{oracle}</span>. No oracle is deployed.
    </div>
  )
}

export const RowItem = ({
  label,
  value,
}: {
  label: string
  value: string | JSX.Element
}): JSX.Element => {
  return (
    <div className="grid-grid-cols-1 grid gap-2 text-sm md:grid-cols-3">
      <div className="col-span-1">{label}</div>
      <div className="md:col-span-2">{value}</div>
    </div>
  )
}

export const PairName = ({ pairName }: { pairName: string }): JSX.Element => {
  const pairParts = pairName.split('-')
  const baseTokenMetadata = useTokenMetadata(pairParts[0])
  const quoteTokenMetadata = useTokenMetadata(pairParts[1])

  return (
    <>
      {baseTokenMetadata?.symbol}/{quoteTokenMetadata?.symbol}
    </>
  )
}

export const ScaleFactorSelector = <FormType extends FieldValues>({
  control,
  inputName,
  setValue,
}: {
  control: Control<FormType>
  inputName: Path<FormType>
  setValue: UseFormSetValue<FormType>
}): JSX.Element => {
  return (
    <NumberSelectInput
      control={control}
      inputName={inputName}
      defaultVal={DEFAULT_SCALED_OFFER_FACTOR}
      options={SCALED_FACTOR_OPTIONS.map((factor) => {
        return {
          value: factor,

          display: () => {
            if (factor === FALLBACK_DEFAULT_SCALED_OFFER_FACTOR) {
              return <div>Default</div>
            }
            return <div>{`${factor}%`}</div>
          },
        }
      })}
      setValue={setValue}
      placeholder={'0%'}
      decimalScale={4}
      suffix={'%'}
      minVal={-20}
      maxVal={20}
      isDisabled={false}
      hideSelectedValue={false}
    />
  )
}

export const OracleSelector = <FormType extends FieldValues>({
  control,
  inputName,
  setValue,
  setError,
}: {
  control: Control<FormType>
  inputName: Path<FormType>
  setValue: UseFormSetValue<FormType>
  setError: UseFormSetError<FormType>
}): JSX.Element => {
  const chain = useAppSelector(selectWeb3Chain)

  return (
    <InputRow
      label="Oracle"
      tooltip="This contract provides token prices for the Swapper"
      link="https://github.com/0xSplits/protocol"
      input={
        <AddressSelectInput
          control={control}
          inputName={inputName}
          options={[
            {
              value: getSplitsUniV3OracleAddress(chain?.id ?? 1),

              display: () => (
                <div className="flex items-center space-x-2">
                  <div className="flex rounded-full bg-gradient-to-br from-gray-600 to-gray-900">
                    <Image
                      src="/logo_dark.svg"
                      width={18}
                      height={18}
                      alt="splits logo"
                    />
                  </div>
                  <div>{SPLITS_UNI_V3_ORACLE_NAME}</div>
                </div>
              ),
            },
          ]}
          emptyText={'Enter Oracle'}
          setValue={setValue}
          setError={setError}
        />
      }
    />
  )
}

export const ScaleFactorInfo = ({
  swapper,
}: {
  swapper: ISwapper
}): JSX.Element => {
  const sortedPairs = sortBy(Object.keys(swapper.scaledOfferFactorOverrides), [
    (key) => {
      return -(key === 'default')
    },
    (key) => {
      return -key
    },
  ])

  const [isExpanded, setIsExpanded] = useState(false)

  return (
    <div className="space-y-3">
      <div
        className="flex cursor-pointer items-center"
        onClick={() => setIsExpanded(!isExpanded)}
      >
        {displayPercentage(
          Number(PERCENTAGE_SCALE) - swapper.defaultScaledOfferFactor,
        )}{' '}
        default
        {sortedPairs.length > 0 && (
          <ChevronDownIcon
            className={`ml-0.5 h-4 w-4 transform transition ${
              isExpanded && `-rotate-180`
            }`}
          />
        )}
      </div>
      {isExpanded && sortedPairs.length > 0 && (
        <div>
          <div className="overflow-clip rounded-sm border border-gray-200 bg-transparent dark:border-gray-700">
            <table className="table w-full table-fixed text-left text-xs">
              <thead className="bg-gray-50 dark:bg-white/5">
                <tr>
                  <th className="p-2 font-normal">Pair override</th>
                  <th className="p-2 font-normal">Discount incentive</th>
                </tr>
              </thead>
              <tbody>
                {sortedPairs.map((pair, index) => (
                  <PairRow
                    key={`uni-v3-pair-${index}`}
                    pairName={pair}
                    scaledOfferFactor={
                      swapper.scaledOfferFactorOverrides[pair].scaledOfferFactor
                    }
                  />
                ))}
              </tbody>
            </table>
          </div>
        </div>
      )}
    </div>
  )
}

const PairRow = ({
  pairName,
  scaledOfferFactor,
}: {
  pairName: string
  scaledOfferFactor: number
}): JSX.Element => {
  return (
    <tr className="text-black even:bg-gray-50/50 dark:text-white dark:even:bg-white/[2%]">
      <td className="border-t border-gray-100 p-2 text-left dark:border-gray-800">
        {pairName === 'default' ? 'Default' : <PairName pairName={pairName} />}
      </td>
      <td className="border-t border-gray-100 p-2 dark:border-gray-800">
        {displayPercentage(Number(PERCENTAGE_SCALE) - scaledOfferFactor)}
      </td>
    </tr>
  )
}

export const PASS_THROUGH_TOKEN_ADDRESS = 'pass-through'

export const DiversifierOutputTokenSelector = <FormType extends FieldValues>({
  control,
  inputName,
  setValue,
  setError,
  isDisabled = false,
}: {
  control: Control<FormType>
  inputName: Path<FormType>
  setValue: UseFormSetValue<FormType>
  setError: UseFormSetError<FormType>
  isDisabled?: boolean
}): JSX.Element => {
  const chain = useAppSelector(selectWeb3Chain)
  const inputVal = useWatch({
    control,
    name: inputName,
  })
  const tokenMetadata = useTokenMetadata(inputVal)

  const noSwapOption = <div>Forward as is (no swap)</div>

  if (!chain) return <></>

  return (
    <AddressSelectInput
      control={control}
      inputName={inputName}
      options={[
        {
          value: PASS_THROUGH_TOKEN_ADDRESS,

          display: () => {
            return noSwapOption
          },
        },
      ].concat(
        getPopularTokens(chain.id).map((token) => {
          return {
            value: token.address,

            display: () => (
              <TokenWithoutMetadata
                token={token.address}
                chainId={chain.id}
                size={20}
                displaySymbol
              />
            ),
          }
        }),
      )}
      emptyText={'Select token'}
      setValue={setValue}
      setError={setError}
      validationFunc={getValidateTokenFunc(chain.id)}
      validAddressDisplay={(address) => {
        if (address === PASS_THROUGH_TOKEN_ADDRESS) return noSwapOption
        return (
          <>
            <TokenLogo tokenMetadata={tokenMetadata} size={18} />
            <div>{tokenMetadata?.symbol}</div>
          </>
        )
      }}
      isDisabled={isDisabled}
    />
  )
}
