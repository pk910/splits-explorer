import { configureStore } from '@reduxjs/toolkit'

import { ensSlice } from '~/store/ensSlice'
import { eventsSlice } from '~/store/eventsSlice'
import { pageSlice } from '~/store/pageSlice'
import { settingsSlice } from '~/store/settingsSlice'
import { splitsSlice } from '~/store/splitsSlice'
import { tokensSlice } from '~/store/tokensSlice'

export const store = configureStore({
  reducer: {
    ens: ensSlice.reducer,
    events: eventsSlice.reducer,
    page: pageSlice.reducer,
    settings: settingsSlice.reducer,
    splits: splitsSlice.reducer,
    tokens: tokensSlice.reducer,
  },
  middleware: (getDefaultMiddleware) =>
    getDefaultMiddleware({
      serializableCheck: false,
    }),
})

// Infer the `RootState` and `AppDispatch` types from the store itself
export type RootState = ReturnType<typeof store.getState>
export type AppDispatch = typeof store.dispatch
