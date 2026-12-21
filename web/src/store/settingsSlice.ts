import { createSlice, PayloadAction } from '@reduxjs/toolkit'

import type { RootState } from '~/store/store'

interface SettingsState {
  testnetMode: boolean | undefined
}

const initialState: SettingsState = {
  testnetMode: undefined,
}

export const settingsSlice = createSlice({
  name: 'settings',
  initialState,
  reducers: {
    updateTestnetMode: (state, action: PayloadAction<boolean>) => {
      state.testnetMode = action.payload
    },
  },
})

export const settingsActions = settingsSlice.actions

// NOTE: Undefined until the saved value is read from local storage. Should only be used for initial setup
export const selectTestnetModeInit = (state: RootState): boolean | undefined =>
  state.settings.testnetMode

// Use this selector to get the testnet mode
export const selectTestnetMode = (state: RootState): boolean =>
  state.settings.testnetMode ?? false
