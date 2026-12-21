import React, { useEffect, forwardRef } from 'react'

import { XIcon } from 'lucide-react'

import LoadingSpinner from '~/components/LoadingSpinner'
import Tooltip from '~/components/Tooltip'
import Button from '~/components/ui/button'
import { cn } from '~/utils/tailwind-utils'
interface InputProps extends Omit<
  React.InputHTMLAttributes<HTMLInputElement>,
  'prefix'
> {
  message?: string
  error?: string
  autoSelect?: boolean
  autoFocus?: boolean
  value?: string
  displayMessage?: string
  autoComplete?: string
  disabledTooltipMessage?: string
  disabled?: boolean
  asComponent?: () => JSX.Element
  onClearInput?: () => void
  secondaryDisplay?: JSX.Element
  prefix?: JSX.Element
  unit?: string
  unitClassName?: string
  isLoading?: boolean
  backgroundShadow?: boolean
  focusRing?: boolean
  prefixPadding?: boolean
  rounded?: boolean
  messageClassName?: string
  messagePositionClassName?: string
}

const Input = forwardRef<HTMLInputElement, InputProps>(
  (
    {
      name,
      placeholder,
      onChange,
      onBlur,
      autoSelect,
      autoFocus,
      message,
      error,
      value,
      type = 'text',
      autoComplete = 'off',
      disabledTooltipMessage = '',
      disabled = false,
      asComponent,
      onClearInput,
      secondaryDisplay,
      prefix,
      onFocus,
      onKeyDown,
      onMouseUp,
      inputMode,
      className,
      unit,
      unitClassName,
      isLoading = false,
      backgroundShadow = true,
      focusRing = true,
      prefixPadding = true,
      rounded = true,
      messageClassName,
      messagePositionClassName,
      id,
    }: InputProps,
    ref,
  ): JSX.Element => {
    const inputElement = React.useRef<HTMLInputElement>(null)
    useEffect(() => {
      if (inputElement.current) {
        if (autoSelect) inputElement.current.select()
        else if (autoFocus) inputElement.current.focus()
      }
    }, [autoFocus, autoSelect])

    const Component = asComponent || 'input'
    return (
      <div
        className={cn(
          'Input relative w-full flex-grow overflow-hidden transition',
          {
            'rounded-xl': rounded,
            'ring-blue-500 focus-within:ring-2': focusRing,
            'bg-gray-50 dark:bg-gray-900': backgroundShadow,
          },
        )}
      >
        <Tooltip
          content={disabledTooltipMessage}
          isDisabled={!disabled || !disabledTooltipMessage}
        >
          <div className="flex w-full items-center justify-between gap-px">
            {prefix && (
              <div className={cn('shrink-0 pr-0', { 'p-3': prefixPadding })}>
                {prefix}
              </div>
            )}
            <div className="relative min-w-0 shrink grow overflow-hidden">
              {unit && value && (
                <div
                  className={cn(
                    'pointer-events-none absolute select-none text-nowrap p-3 text-base md:text-sm',
                    unitClassName,
                  )}
                >
                  <span className="opacity-0">{value}</span>&nbsp;
                  <span className="text-gray-400">{unit}</span>
                </div>
              )}
              <Component
                id={id}
                className={cn(
                  `flex w-full items-center space-x-2 bg-transparent p-3 text-base transition focus:outline-none md:text-sm ${
                    disabled && 'cursor-not-allowed'
                  }`,
                  { 'opacity-60': isLoading },
                  className,
                )}
                placeholder={placeholder}
                autoComplete={autoComplete}
                autoFocus={autoFocus}
                type={type}
                disabled={disabled}
                name={name}
                value={value}
                onChange={onChange}
                onBlur={onBlur}
                onFocus={onFocus}
                onKeyDown={onKeyDown}
                onMouseUp={onMouseUp}
                inputMode={inputMode}
                ref={ref}
              />
              {(error || message) && (
                <InputMessage
                  isError={!!error}
                  message={error || message}
                  className={messageClassName}
                  positionClassName={messagePositionClassName}
                />
              )}
            </div>

            {isLoading ? (
              <div className="px-3 opacity-60">
                <LoadingSpinner size="lg" />
              </div>
            ) : (
              secondaryDisplay
            )}
            {onClearInput && (
              <Button
                type="button"
                onClick={onClearInput}
                className="InputButton h-full rounded-none focus:ring-0"
                variant="tertiary"
              >
                <Button asChild circle size="xs" variant="gray">
                  <XIcon />
                </Button>
              </Button>
            )}
          </div>
        </Tooltip>
      </div>
    )
  },
)
Input.displayName = 'Input'

export const InputMessage = ({
  message,
  isError,
  className,
  positionClassName,
}: {
  message?: string
  isError?: boolean
  className?: string
  positionClassName?: string
}) => {
  return message ? (
    <div
      className={
        // Note: this is absolutely positioned so the parent input should
        // have position: relative in order for it to display properly.
        cn(
          'absolute -bottom-0.5 left-3 z-10 flex select-none items-center px-px text-[12px]',
          positionClassName,
        )
      }
    >
      <p
        className={cn(
          {
            'text-red-500 dark:text-red-400': isError,
            'text-green-500 dark:text-green-400': !isError,
          },
          className,
        )}
      >
        {message}
      </p>
    </div>
  ) : (
    <div />
  )
}

export default Input
