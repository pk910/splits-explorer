// What the forms that create a Swapper and a Diversifier share: the
// settings that fold out, the discounts for single pairs of tokens, and
// the note on which tokens the oracle can price.

import React, { useEffect, useState } from 'react'

import { InformationCircleIcon, XMarkIcon } from '@heroicons/react/20/solid'
import { ChevronDown } from 'lucide-react'
import {
  Control,
  FieldArrayWithId,
  UseFieldArrayAppend,
  UseFieldArrayRemove,
  UseFormSetValue,
  useForm,
  useWatch,
} from 'react-hook-form'
import { isAddress } from 'viem'

import Group, { GroupButton } from '~/components/Group'
import Message from '~/components/Message'
import { PairName, ScaleFactorSelector } from '~/components/SwapperDisplay'
import InputRow from '~/components/inputs/InputRow'
import TokenInput from '~/components/inputs/custom/TokenInput'
import Button from '~/components/ui/button'
import { SupportedChainId } from '~/constants/chains'
import { loadOracle } from '~/data'
import { useMultiTokenMetadata, useTokenMetadata } from '~/hooks/useTokens'
import { IOracle } from '~/types'
import { captureException } from '~/utils/errors'
import {
  DEFAULT_SCALED_OFFER_FACTOR,
  getSupportedOracleInputTokens,
} from '~/utils/swapper'

// The discount a token gets when it is traded into itself, which is the
// trade between the native token and its wrapped form.
export const SAME_TOKEN_SCALED_OFFER_FACTOR = 0.1

// A discount for one pair of tokens. The pair is "input-output", both as
// addresses.
export type PairOverridesForm = {
  pairOverrides: { pairId: string; scaledOfferFactor: number }[]
}

export const pairIdOf = (input: string, output: string): string =>
  `${input}-${output}`

// The pairs as a creation takes them.
export const pairOverridesOf = (
  pairOverrides: PairOverridesForm['pairOverrides'],
): { base: string; quote: string; scaledOfferFactor: number }[] =>
  pairOverrides.map(({ pairId, scaledOfferFactor }) => {
    const [base, quote] = pairId.split('-')
    return { base, quote, scaledOfferFactor }
  })

// "Advanced settings": closed until asked for.
export const AdvancedSettings = ({
  children,
}: {
  children: React.ReactNode
}): JSX.Element => {
  const [isOpen, setIsOpen] = useState(false)
  return (
    <div>
      <button
        type="button"
        aria-expanded={isOpen}
        className="mt-2 flex items-center text-xs text-gray-500 focus:outline-none"
        onClick={() => setIsOpen(!isOpen)}
      >
        Advanced settings
        <ChevronDown
          className={`ml-0.5 h-3.5 w-3.5 transition ${isOpen ? '-rotate-180' : ''}`}
        />
      </button>
      {isOpen && <div className="mt-2 pl-3">{children}</div>}
    </div>
  )
}

// The discount for whoever makes the trade, and the discounts of single
// pairs. `outputTokens` are the tokens the contract swaps into; with one,
// a new pair asks for its input token only, with several for both.
export const DiscountSettings = ({
  defaultInput,
  control,
  setValue,
  fields,
  append,
  remove,
  outputTokens,
  isPairChosen,
}: {
  // The row of the discount that holds for every other pair.
  defaultInput: JSX.Element
  control: Control<PairOverridesForm>
  setValue: UseFormSetValue<PairOverridesForm>
  fields: FieldArrayWithId<PairOverridesForm, 'pairOverrides', 'id'>[]
  append: UseFieldArrayAppend<PairOverridesForm, 'pairOverrides'>
  remove: UseFieldArrayRemove
  outputTokens: string[]
  // Both tokens of a new pair are chosen, not only its input.
  isPairChosen?: boolean
}): JSX.Element => {
  const [isAdding, setIsAdding] = useState(false)
  const {
    control: newPairControl,
    setValue: setNewPairValue,
    setError: setNewPairError,
    reset: resetNewPair,
  } = useForm<{ input: string; output: string }>({
    mode: 'onChange',
    defaultValues: { input: '', output: '' },
  })
  const input = useWatch({ control: newPairControl, name: 'input' })
  const chosenOutput = useWatch({ control: newPairControl, name: 'output' })
  const output = isPairChosen ? chosenOutput : (outputTokens[0] ?? '')

  const pairIds = fields.map((field) => field.pairId)
  const pairKey = pairIds.join(',')
  useEffect(() => {
    if (!isAdding || !isAddress(input) || !isAddress(output)) return
    const pairId = pairIdOf(input, output)
    // A pair has one discount.
    if (pairKey.split(',').includes(pairId)) return
    append({ pairId, scaledOfferFactor: DEFAULT_SCALED_OFFER_FACTOR })
    resetNewPair()
    setIsAdding(false)
  }, [isAdding, input, output, pairKey, append, resetNewPair])

  const stopAdding = () => {
    resetNewPair()
    setIsAdding(false)
  }
  const removeButton = (onClick: () => void) => (
    <div className="w-8 shrink-0">
      <Button type="button" circle onClick={onClick} size="xs" variant="gray">
        <XMarkIcon />
      </Button>
    </div>
  )

  return (
    <Group>
      <Message
        variant="warning"
        className="rounded-b-none rounded-t-xl"
        icon={<InformationCircleIcon className="w-4" />}
      >
        <p>
          We <span className="font-semibold">strongly encourage</span> using the
          default settings. Changing these token-pair overrides can lead to
          undesirable outcomes.
        </p>
      </Message>
      {defaultInput}
      <>
        {fields.map((field, index) => (
          <InputRow
            key={field.id}
            label={<PairName pairName={field.pairId} />}
            input={
              <div className="flex items-center">
                <div className="w-full">
                  <ScaleFactorSelector
                    control={control}
                    inputName={`pairOverrides.${index}.scaledOfferFactor`}
                    setValue={setValue}
                  />
                </div>
                {removeButton(() => remove(index))}
              </div>
            }
          />
        ))}
      </>
      {!isAdding ? (
        <GroupButton
          isDisabled={outputTokens.length === 0}
          onClick={() => setIsAdding(true)}
        >
          Add override
        </GroupButton>
      ) : isPairChosen ? (
        <div className="flex items-center gap-2 bg-gray-50 text-xs dark:bg-gray-900">
          <div className="min-w-0 flex-1">
            <TokenInput
              control={newPairControl}
              inputName={'input'}
              setValue={setNewPairValue}
              setError={setNewPairError}
              emptyText="Select input"
            />
          </div>
          <div>/</div>
          <div className="min-w-0 flex-1">
            <TokenInput
              control={newPairControl}
              inputName={'output'}
              setValue={setNewPairValue}
              setError={setNewPairError}
              emptyText="Select output"
            />
          </div>
          {removeButton(stopAdding)}
        </div>
      ) : (
        <InputRow
          label="Token to override"
          input={
            <div className="flex items-center">
              <div className="w-full">
                <TokenInput
                  control={newPairControl}
                  inputName={'input'}
                  setValue={setNewPairValue}
                  setError={setNewPairError}
                  hiddenTokens={[
                    ...outputTokens,
                    ...pairIds.map((pairId) => pairId.split('-')[0]),
                  ]}
                />
              </div>
              {removeButton(stopAdding)}
            </div>
          }
        />
      )}
    </Group>
  )
}

// The oracle at an address as the store has it. Undefined while it is
// read and when the store has none there.
export const useOracle = (
  chainId: SupportedChainId | undefined,
  address: string,
): { oracle: IOracle | undefined; isLoaded: boolean } => {
  const [loaded, setLoaded] = useState<{
    key: string
    oracle: IOracle | undefined
  }>()
  const key = chainId && isAddress(address) ? `${chainId}:${address}` : ''
  useEffect(() => {
    if (!key || !chainId) return
    let isCurrent = true
    loadOracle(chainId, address)
      .catch((error) => {
        captureException(error)
        return undefined
      })
      .then((oracle) => {
        if (isCurrent) setLoaded({ key, oracle })
      })
    return () => {
      isCurrent = false
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key])
  return loaded?.key === key
    ? { oracle: loaded.oracle, isLoaded: true }
    : { oracle: undefined, isLoaded: false }
}

const listed = (names: string[]): string =>
  names.length < 2
    ? names.join('')
    : `${names.slice(0, -1).join(', ')} and ${names[names.length - 1]}`

// Which tokens a Swapper with this output token and oracle swaps by
// itself: those the oracle has a price for.
export const SwappedTokensNote = ({
  chainId,
  oracleAddress,
  outputToken,
}: {
  chainId: SupportedChainId
  oracleAddress: string
  outputToken: string
}): JSX.Element | null => {
  const { oracle, isLoaded } = useOracle(chainId, oracleAddress)
  const inputTokens =
    oracle && isAddress(outputToken)
      ? getSupportedOracleInputTokens(oracle, outputToken, chainId)
      : []
  const inputs = useMultiTokenMetadata(inputTokens, chainId)
  const output = useTokenMetadata(outputToken, chainId)

  if (!isLoaded || !oracle || !isAddress(outputToken)) return null
  if (oracle.type !== 'uniswapV3TWAP') return null
  if (inputTokens.length === 0)
    return (
      <Message variant="info" icon={<InformationCircleIcon className="w-4" />}>
        <div className="space-y-2">
          <p>
            Sorry, this output token has no liquidity pools with this oracle.
          </p>
          <p>
            The Swapper owner can still initiate trades as long as a valid
            Uniswap pool exists for the input and output tokens.
          </p>
        </div>
      </Message>
    )
  return (
    <Message variant="info" icon={<InformationCircleIcon className="w-4" />}>
      <p>
        {listed(inputs.map((token) => token?.symbol ?? ''))} will be swapped to{' '}
        {output?.symbol}
      </p>
    </Message>
  )
}
