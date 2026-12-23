// "Select all" for a list whose rows are ticked one by one before an
// action. It acts on the rows that can be ticked: a row that is not shown
// or is disabled is passed in as not selectable and is left alone.

export type SelectAllRow = { isSelected: boolean; isSelectable: boolean }

// None of the selectable rows is ticked, some are, or all are.
export type SelectAllState = 'none' | 'some' | 'all'

export const selectAllOf = (
  rows: SelectAllRow[],
): {
  // Offered wherever there is a row to tick, also a single one: a list
  // looks the same whatever its length.
  isOffered: boolean
  state: SelectAllState
  // The positions of the rows a click changes: every selectable row that
  // is not ticked yet, or, when all are ticked, all of them.
  toToggle: number[]
} => {
  const selectable = rows
    .map((row, index) => ({ ...row, index }))
    .filter((row) => row.isSelectable)
  const ticked = selectable.filter((row) => row.isSelected)
  const state: SelectAllState =
    ticked.length === 0
      ? 'none'
      : ticked.length === selectable.length
        ? 'all'
        : 'some'
  return {
    isOffered: selectable.length >= 1,
    state,
    toToggle: (state === 'all'
      ? ticked
      : selectable.filter((row) => !row.isSelected)
    ).map((row) => row.index),
  }
}
