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
  },
})

export const eventsActions = eventsSlice.actions

export const selectProcessedEvents = (state: RootState): Dictionary<boolean> =>
  state.events.processed
