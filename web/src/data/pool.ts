// Runs `task` for every item, at most `limit` at a time, and reports how
// many are done. The first failure rejects.
export const forEachLimited = async <T>(
  items: T[],
  limit: number,
  task: (item: T) => Promise<void>,
  onProgress?: (done: number) => void,
): Promise<void> => {
  let next = 0
  let done = 0
  const worker = async () => {
    while (next < items.length) {
      await task(items[next++])
      onProgress?.(++done)
    }
  }
  await Promise.all(
    Array.from({ length: Math.min(limit, items.length) }, worker),
  )
}
