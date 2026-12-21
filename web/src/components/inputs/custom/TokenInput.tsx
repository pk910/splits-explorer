import React from 'react'

import {
  Control,
  FieldValues,
  Path,
  UseFormSetError,
  UseFormSetValue,
} from 'react-hook-form'
import { isAddress } from 'viem'

import { TokenWithoutMetadata } from '~/components/TokenLogo'
import AddressSelectInput from '~/components/inputs/AddressSelectInput'
import { SupportedChainId } from '~/constants/chains'
import { useAppSelector } from '~/hooks/redux'
import { selectWeb3Chain } from '~/store/splitsSlice'
import { getReadPublicClient } from '~/utils/requests'
import { getPopularTokens, getTokenData } from '~/utils/tokens'

const TokenInput = <FormType extends FieldValues>({
  control,
  inputName,
  setValue,
  setError,
  hiddenTokens,
  emptyText,
  className,
  chainId: chainIdProp,
}: {
  control: Control<FormType>
  inputName: Path<FormType>
  setValue: UseFormSetValue<FormType>
  setError: UseFormSetError<FormType>
  hiddenTokens?: string[]
  emptyText?: string
  className?: string
  chainId?: SupportedChainId
}): JSX.Element => {
  const chain = useAppSelector(selectWeb3Chain)

  const chainId = chainIdProp ?? chain?.id

  if (!chainId) return <></>

  return (
    <AddressSelectInput
      control={control}
      inputName={inputName}
      className={className}
      options={getPopularTokens(chainId)
        .filter((token) => {
          if (hiddenTokens && hiddenTokens.length > 0) {
            return !hiddenTokens.includes(token.address)
          }
          return true
        })
        .map((token) => {
          return {
            value: token.address,

            display: () => (
              <TokenWithoutMetadata
                className="mr-2"
                token={token.address}
                chainId={chainId}
                size={20}
                displaySymbol
              />
            ),
          }
        })}
      emptyText={emptyText ?? 'Select token'}
      setValue={setValue}
      setError={setError}
      validationFunc={getValidateTokenFunc(chainId)}
      validAddressDisplay={(token) => {
        return (
          <TokenWithoutMetadata
            token={token}
            chainId={chainId}
            size={20}
            displaySymbol
          />
        )
      }}
      showAvatar={false}
    />
  )
}

export const getValidateTokenFunc = (
  chainId: SupportedChainId,
): ((address: string) => Promise<boolean | string>) => {
  return async (address) => {
    if (!isAddress(address)) return 'Invalid address'

    const readPublicClient = getReadPublicClient(chainId)
    const valueMetadata = await getTokenData(chainId, address, readPublicClient)
    if (valueMetadata.symbol === 'UNKNOWN' || !valueMetadata.decimals)
      return 'Invalid ERC20'

    return true
  }
}

export default TokenInput
