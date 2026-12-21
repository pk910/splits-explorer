import { createSlice } from '@reduxjs/toolkit'

import { RootState } from '~/store/store'

interface PageState {
  isModalOpen: boolean
}

const initialState: PageState = {
  isModalOpen: false,
}

export const pageSlice = createSlice({
  name: 'page',
  initialState,
  reducers: {
    openModal: (state) => {
      state.isModalOpen = true
    },
    closeModal: (state) => {
      state.isModalOpen = false
    },
  },
})

export const pageActions = pageSlice.actions

export const selectIsModalOpen = (state: RootState): boolean =>
  state.page.isModalOpen
