import { createSlice, PayloadAction } from '@reduxjs/toolkit'
import { Dictionary } from 'lodash'
import { Log } from 'viem'

import type { RootState } from '~/store/store'

interface EventsState {
  processed: Dictionary<boolean>
}

const initialState: EventsState = {
  processed: {},
}

export const eventsSlice = createSlice({
  name: 'events',
  initialState,
  reducers: {
    processEvent: (state, action: PayloadAction<Log>) => {
      const event = action.payload
      if (!event.transactionHash || typeof event.logIndex !== 'number') return

      state.processed[event.transactionHash + event.logIndex] = true
    },
    // Events whose effect is no longer in the data: the account they
    // changed has been read again since.
    forgetEvents: (state, action: PayloadAction<string[]>) => {
      action.payload.forEach((key) => {
        delete state.processed[key]
      })
    },
  },
})

export const eventsActions = eventsSlice.actions

export const selectProcessedEvents = (state: RootState): Dictionary<boolean> =>
  state.events.processed
