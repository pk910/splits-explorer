import { createContext } from 'react'

import { IAccountType } from '~/types'

// What the addresses shown in one part of a page are, by lower-cased
// address, where the data of that part says so: an activity line names the
// account types of its addresses, a contract those of its recipients. An
// avatar inside takes its icon from here, so it is right before the
// address's own file has been read, and stays the same after.
export const KnownAccountTypesContext = createContext<{
  [address: string]: IAccountType['type']
}>({})
