import * as React from 'react'

import { Slot } from '@radix-ui/react-slot'
import { cva, type VariantProps } from 'class-variance-authority'

import LoadingSpinner from '~/components/LoadingSpinner'
import Tooltip from '~/components/Tooltip'
import { cn } from '~/utils/tailwind-utils'

const buttonVariants = cva(
  'Button flex items-center justify-center transition focus:outline-none focus:ring-2 ring-primary-500',
  {
    variants: {
      variant: {
        default: 'text-white dark:text-black bg-gray-900 dark:bg-gray-300',
        secondary:
          'focus:ring-0 bg-white dark:bg-black hover:bg-gray-100 dark:hover:bg-gray-700 border border-gray-200 dark:border-gray-600',
        gray: 'bg-gray-500 text-white',
        danger: 'text-white bg-red-500 hover:bg-red-600',
        warning: 'bg-yellow-300 hover:bg-yellow-400 border-yellow-400 border',
        tertiary: 'hover:bg-gray-100 dark:hover:bg-gray-700',
        secondaryAction: 'text-primary-500 bg-transparent',
        appAction: 'text-white bg-primary-500 hover:bg-primary-600',
        newAppAction:
          'w-full rounded-xl font-normal justify-start p-3 text-base md:text-sm text-primary-500 bg-gray-50 dark:bg-gray-900 hover:bg-gray-100 focus:bg-gray-100 dark:hover:bg-gray-900 dark:focus:bg-gray-800 transition focus:outline-none [&>div]:justify-start',
        dropdown:
          'text-white dark:text-black bg-gray-900 dark:bg-gray-300 rounded-l-lg',
      },
      size: {
        xs: 'text-xs py-1 px-3',
        sm: 'text-sm',
        md: 'text-sm',
        lg: 'text-md',
      },
    },
    defaultVariants: {
      variant: 'default',
      size: 'md',
    },
  },
)

const circleButtonVariants = cva('', {
  variants: {
    size: {
      xs: 'h-4 w-4 p-[2px]',
      sm: 'h-6 w-6 p-1',
      md: 'h-8 w-8 p-1',
      lg: 'h-10 w-10 p-1',
    },
  },
  defaultVariants: {
    size: 'md',
  },
})

export interface ButtonProps
  extends
    Omit<React.ButtonHTMLAttributes<HTMLButtonElement>, 'prefix'>,
    VariantProps<typeof buttonVariants> {
  asChild?: boolean
  isDisabled?: boolean
  isLoading?: boolean
  fullWidth?: boolean
  prefix?: JSX.Element
  suffix?: JSX.Element
  circle?: boolean
  rounded?: boolean
  alignLeft?: boolean
  disabledReason?: string
}

const Button = React.forwardRef<HTMLButtonElement, ButtonProps>(
  (
    {
      variant,
      size,
      asChild = false,
      isDisabled,
      isLoading,
      fullWidth,
      prefix,
      suffix,
      circle,
      alignLeft,
      rounded,
      className,
      ...props
    },
    ref,
  ) => {
    const handleClick = (e: React.MouseEvent<HTMLButtonElement>) => {
      if (isDisabled || isLoading) {
        return
      } else {
        props.onClick?.(e)
      }
    }

    const Component = asChild ? Slot : 'button'
    const hasIcon = prefix || suffix

    const whiteLoadingSpinnerVariants = [
      'appAction',
      'danger',
      'default',
      'gray',
    ]
    const blackLoadingSpinnerVariants = ['warning', 'secondary']
    const loadingSpinnerVariant =
      variant && whiteLoadingSpinnerVariants.includes(variant)
        ? 'white'
        : variant && blackLoadingSpinnerVariants.includes(variant)
          ? 'black'
          : null

    if (circle) {
      return (
        <Component
          className={cn(
            'flex flex-col !rounded-full',
            buttonVariants({ variant, size }),
            circleButtonVariants({ size }),
            {
              // TODO: figure out if we can somehow pass isDisabled into the variants
              'cursor-default opacity-50 hover:shadow-none': isDisabled,
              ...(isDisabled && {
                'dark:hover:bg-gray-300': variant === 'default',
                'dark:hover:border-white/20': variant === 'secondary',
              }),
              'cursor-wait dark:hover:bg-gray-300': isLoading,
            },
            className,
          )}
          ref={ref}
          onClick={handleClick}
          disabled={isDisabled || isLoading}
          {...props}
        >
          {isLoading ? (
            <LoadingSpinner variant={loadingSpinnerVariant} />
          ) : (
            props.children
          )}
        </Component>
      )
    }

    return (
      <Component
        className={cn(
          'whitespace-nowrap rounded-lg px-4 py-2 text-sm font-medium',
          buttonVariants({ variant, size }),

          {
            'cursor-pointer': !isDisabled && !isLoading,
            // TODO: figure out if we can somehow pass isDisabled into the variants
            'cursor-default opacity-50 hover:shadow-none': isDisabled,
            ...(isDisabled && {
              'dark:hover:bg-gray-300': variant === 'default',
              'dark:hover:border-white/20': variant === 'secondary',
            }),
            'cursor-wait dark:hover:bg-gray-300': isLoading,
            'w-full': fullWidth,
            'rounded-full': rounded,
          },
          className,
        )}
        ref={ref}
        onClick={handleClick}
        disabled={isDisabled || isLoading}
        {...props}
      >
        <div
          className={cn(
            'flex w-full flex-row items-center gap-2 [&_svg]:inline [&_svg]:h-4 [&_svg]:w-4',
            alignLeft ? '!justify-start' : 'justify-center',
          )}
        >
          {prefix && isLoading ? (
            <LoadingSpinner variant={loadingSpinnerVariant} />
          ) : (
            prefix
          )}
          {!hasIcon && isLoading && (
            <LoadingSpinner variant={loadingSpinnerVariant} />
          )}
          {props.children}
          {suffix && isLoading ? (
            <LoadingSpinner variant={loadingSpinnerVariant} />
          ) : (
            suffix
          )}
        </div>
      </Component>
    )
  },
)
Button.displayName = 'Button'

const ButtonWithOptionalDisabledToolTip = React.forwardRef<
  HTMLButtonElement,
  ButtonProps
>((props: ButtonProps, ref): JSX.Element => {
  const { isDisabled, disabledReason } = props
  if (isDisabled && disabledReason) {
    return (
      <Tooltip content={disabledReason}>
        <Button {...props} ref={ref} />
      </Tooltip>
    )
  }
  return <Button {...props} ref={ref} />
})
ButtonWithOptionalDisabledToolTip.displayName =
  'ButtonWithOptionalDisabledToolTip'

export default ButtonWithOptionalDisabledToolTip
