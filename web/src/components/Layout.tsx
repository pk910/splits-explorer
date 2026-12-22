import React, { useCallback, useState } from 'react'

import {
  HomeIcon,
  MagnifyingGlassIcon,
  MapIcon,
  PencilSquareIcon,
} from '@heroicons/react/24/outline'
import { usePathname } from 'next/navigation'

import Link from '~/components/Link'
import { SearchModal } from '~/components/Search'
import SiteNotice from '~/components/SiteNotice'
import AccountMenu from '~/components/wallet/AccountMenu'
import { ConnectWalletMobile } from '~/components/wallet/ConnectWallet'
import { useAppDispatch, useAppSelector } from '~/hooks/redux'
import useKeyup from '~/hooks/useKeyup'
import { selectIsModalOpen } from '~/store/pageSlice'
import { selectTestnetMode, settingsActions } from '~/store/settingsSlice'
import { isMobileDevice } from '~/utils/devices'
import { cn } from '~/utils/tailwind-utils'

function MenuItem({
  className,
  path,
  icon,
  title,
  isActive,
  onClick,
}: {
  className?: string
  path?: string
  icon: JSX.Element
  title: string
  isActive?: boolean
  onClick?: () => void
}): JSX.Element {
  const item = (
    <div
      className={cn(
        'group flex cursor-pointer items-center justify-center space-x-2.5 rounded-lg px-2 py-2 transition md:w-full md:justify-start',
        className,
        {
          'bg-black/5 dark:bg-white/10': isActive,
          'hover:bg-black/5 dark:hover:bg-white/5': !isActive,
        },
      )}
    >
      <div
        className={cn('relative flex transition', {
          'text-primary-500': isActive,
          'text-gray-500 md:text-black md:dark:text-white': !isActive,
        })}
      >
        {icon}
      </div>
      <div className="hidden w-full overflow-hidden md:flex md:justify-between">
        {title}
      </div>
    </div>
  )
  if (onClick) return <div onClick={onClick}>{item}</div>
  if (path) return <Link path={path}>{item}</Link>
  return item
}

function MenuButtonItem({
  className,
  isActive,
  onClick,
  icon,
  title,
  shortcut,
}: {
  className?: string
  isActive?: boolean
  onClick: React.MouseEventHandler<HTMLButtonElement>
  icon: JSX.Element
  title: string
  shortcut?: string
}): JSX.Element {
  return (
    <button
      onClick={onClick}
      className={cn(
        'group flex cursor-pointer items-center justify-between rounded-[40px] p-2 text-sm transition md:w-full md:bg-black/5 md:hover:bg-black/10 md:dark:bg-white/10 md:dark:hover:bg-white/20',
        className,
        {
          'text-black': isActive,
          'text-gray-500': !isActive,
        },
      )}
    >
      <div className="hidden md:block"></div>
      <div className="flex items-center space-x-2">
        <div className="">{icon}</div>
        <div className="hidden md:flex">{title}</div>
      </div>
      <div className="hidden rounded-sm bg-black/5 px-1 font-mono text-xs text-gray-500 md:flex dark:bg-white/10 dark:text-white/50">
        {shortcut}
      </div>
    </button>
  )
}

const Sidebar = ({
  setIsSearchModalOpen,
  isSearchModalOpen,
}: {
  setIsSearchModalOpen: (isOpen: boolean) => void
  isSearchModalOpen: boolean
}) => {
  const testnetMode = useAppSelector(selectTestnetMode)

  return (
    <div
      className={cn(
        'sticky hidden w-[240px] flex-shrink-0 flex-col items-start justify-between bg-white md:flex lg:w-[260px] dark:bg-black',
        'top-0 h-screen',
      )}
    >
      <div className={'flex h-full w-full flex-col justify-between p-6'}>
        <div
          className={cn('flex flex-col space-y-8', {
            'mt-6': testnetMode,
          })}
        >
          <div className="flex flex-col space-y-2">
            <NavigationMenu
              setIsSearchModalOpen={setIsSearchModalOpen}
              isSearchModalOpen={isSearchModalOpen}
            />
          </div>
        </div>
        <AccountSettingsMenu />
      </div>
    </div>
  )
}

const Layout = ({
  children,
  displaySidebar = true,
}: {
  children: React.ReactNode
  displaySidebar?: boolean
}): JSX.Element => {
  const isModalOpen = useAppSelector(selectIsModalOpen)
  const [isSearchModalOpen, setIsSearchModalOpen] = useState(false)
  const pathname = usePathname()

  const testnetMode = useAppSelector(selectTestnetMode)
  const appDispatch = useAppDispatch()

  const handlePageKeyup = useCallback(
    (event: KeyboardEvent) => {
      // Headlessui does not allow two Dialog components to be open at the same time, unless
      // one is nested inside the other. Just disable the search feature for now if a modal
      // is open.
      if (isModalOpen) return // TODO: I think this is not relevant anymore. Should cleanup.

      if (event.target instanceof Element) {
        if (
          event.target.nodeName === 'INPUT' ||
          event.target.nodeName === 'TEXTAREA'
        ) {
          // If the user is typing in an input, don't process any of those keystrokes here
          return
        }
      }
      if (event.code === 'Slash' && pathname !== '/search/')
        setIsSearchModalOpen(true)
    },
    [isModalOpen, pathname],
  )

  useKeyup(handlePageKeyup)

  return (
    <>
      {testnetMode && (
        <div className="fixed inset-x-0 top-0 z-30 flex items-center justify-center bg-blue-800 py-1 text-xs text-blue-50">
          <button
            type="button"
            onClick={() =>
              appDispatch(settingsActions.updateTestnetMode(false))
            }
          >
            Testnet mode enabled &middot; Turn off
          </button>
        </div>
      )}
      <main className="flex text-black dark:text-white">
        {displaySidebar && (
          <Sidebar
            setIsSearchModalOpen={setIsSearchModalOpen}
            isSearchModalOpen={isSearchModalOpen}
          />
        )}
        <div
          className={cn(
            // Room for what stays at the bottom of the window.
            'mx-auto w-full max-w-5xl px-3 pb-48 md:px-6 md:pb-24 lg:px-8 2xl:px-0',
            testnetMode && 'pt-3',
          )}
        >
          {children}
        </div>
        {/* What stays at the bottom of the window: the notice of whose site
            this is, beside the sidebar, and under it the navigation of a
            narrow screen. Dialogs and messages lie above it. */}
        <div
          className={cn(
            'fixed inset-x-0 bottom-0 z-30 flex flex-col',
            displaySidebar && 'md:left-[240px] lg:left-[260px]',
          )}
        >
          <footer className="border-t border-black/5 bg-[#fafafa] px-3 py-2 md:px-6 md:pb-[calc(0.5rem+env(safe-area-inset-bottom))] lg:px-8 dark:border-white/10 dark:bg-[#101010]">
            <SiteNotice className="mx-auto max-w-5xl" />
          </footer>
          <div className="flex w-full items-center justify-evenly border-y border-gray-300 bg-white p-3 shadow-xl md:hidden dark:border-gray-700 dark:bg-black">
            <NavigationMenu
              setIsSearchModalOpen={setIsSearchModalOpen}
              isSearchModalOpen={isSearchModalOpen}
            />
          </div>
        </div>
        {isSearchModalOpen && (
          <SearchModal
            onClose={() => {
              setIsSearchModalOpen(false)
            }}
          />
        )}
      </main>
    </>
  )
}

const NavigationMenu = ({
  setIsSearchModalOpen,
  isSearchModalOpen,
}: {
  setIsSearchModalOpen: (isOpen: boolean) => void
  isSearchModalOpen: boolean
}) => {
  const pathname = usePathname()
  const isMobile = isMobileDevice()

  return (
    <>
      {!isMobile && (
        <div className="md:py-4">
          <MenuButtonItem
            onClick={() => setIsSearchModalOpen(true)}
            icon={<MagnifyingGlassIcon className="w-6" />}
            isActive={isSearchModalOpen}
            title={'Search'}
          />
        </div>
      )}
      <MenuItem
        path={'/'}
        icon={<HomeIcon className="w-5" />}
        title={'Home'}
        isActive={pathname === '/'}
      />
      {isMobile && (
        <MenuButtonItem
          onClick={() => setIsSearchModalOpen(true)}
          icon={<MagnifyingGlassIcon className="w-5" />}
          title={'Search'}
        />
      )}
      <MenuItem
        path={'/accounts'}
        icon={<MapIcon className="w-5" />}
        title={'Explore'}
        isActive={pathname === '/accounts/'}
      />
      <MenuItem
        path={'/new'}
        icon={<PencilSquareIcon className="w-5" />}
        title={'New contract'}
        isActive={pathname.startsWith('/new/')}
      />
      {isMobile && <ConnectWalletMobile />}
    </>
  )
}

const AccountSettingsMenu = () => {
  return <AccountMenu />
}

export default Layout
