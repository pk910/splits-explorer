import React, { useEffect, useMemo, useRef, useState } from 'react'

import { Dialog } from '@headlessui/react'
import { XMarkIcon } from '@heroicons/react/20/solid'

import Modal from '~/components/Modal'
import Button from '~/components/ui/button'
import {
  ChunkEntry,
  ExportPlan,
  ExportProgress,
  ExportRange,
  activitySpan,
  exportSeconds,
  loadChunkIndex,
  planExport,
  runExport,
} from '~/data/export'
import { StoreError } from '~/data/file'
import { PagedSource } from '~/data/paging'
import { ActivityLine } from '~/data/types'
import { useAppSelector } from '~/hooks/redux'
import { selectWeb3PublicClient } from '~/store/splitsSlice'
import { IAccount } from '~/types'
import {
  CSV_HEADER_LINE,
  csvLines,
  getCsvFormattedHistory,
} from '~/utils/account'
import { captureException } from '~/utils/errors'
import { cn } from '~/utils/tailwind-utils'

const DAY_MS = 86_400_000

const PRESETS = [
  { id: 'month', label: 'Last month', days: 30 },
  { id: 'year', label: 'Last year', days: 365 },
  { id: 'all', label: 'All time', days: undefined },
] as const
type Preset = (typeof PRESETS)[number]['id']

// A day as a date field holds it, in the visitor's time.
const toDay = (date: Date): string =>
  `${date.getFullYear()}-${String(date.getMonth() + 1).padStart(2, '0')}-${String(date.getDate()).padStart(2, '0')}`

// The days from..to as moments, both days included.
const toRange = (from: string, to: string): ExportRange | undefined => {
  const start = new Date(`${from}T00:00:00`).getTime()
  const end = new Date(`${to}T23:59:59`).getTime()
  if (Number.isNaN(start) || Number.isNaN(end) || start > end) return undefined
  return { from: Math.floor(start / 1000), to: Math.floor(end / 1000) }
}

const duration = (seconds: number): string =>
  seconds < 2
    ? 'a moment'
    : seconds < 90
      ? `${Math.round(seconds)} seconds`
      : seconds < 90 * 60
        ? `${Math.round(seconds / 60)} minutes`
        : `${Math.round(seconds / 3600)} hours`

// "1,200 lines in about 40 files, about 2 seconds." What is said before
// the reading is what the address's own file and the index of its chunks
// tell; the count is put right as the chunks are read. Where the older
// details may be kept one to a file, the files and the time are a span.
// Where the range ends inside a chunk, the lines, the files and the time
// are the most there can be.
const estimateOf = (plan: ExportPlan): string => {
  const lines = `${plan.isExact ? '' : 'Up to '}${plan.lines.toLocaleString()} lines`
  if (plan.filesAtMost > 1.5 * plan.files + 10)
    return `${lines} in ${plan.files.toLocaleString()} to ${plan.filesAtMost.toLocaleString()} files, ${duration(exportSeconds(plan.files))} to ${duration(exportSeconds(plan.filesAtMost))}: older details are stored one file each.`
  return plan.isExact
    ? `${lines} in about ${plan.files.toLocaleString()} files, about ${duration(exportSeconds(plan.files))}.`
    : `${lines} in up to ${plan.filesAtMost.toLocaleString()} files, at most ${duration(exportSeconds(plan.filesAtMost))}.`
}

const reasonOf = (error: unknown): string =>
  error instanceof StoreError
    ? error.unreachable
      ? 'the server could not be reached'
      : `the server answered ${error.status}`
    : 'a file could not be read'

const save = (parts: string[], name: string) => {
  const url = URL.createObjectURL(new Blob(parts, { type: 'text/csv' }))
  const link = document.createElement('a')
  link.href = url
  link.download = name
  link.click()
  URL.revokeObjectURL(url)
}

const DATE_INPUT =
  'w-full rounded border border-gray-200 bg-transparent px-3 py-2 text-sm transition focus:outline-none focus:ring-2 dark:border-gray-700'

// Asks which days of an account's activity to save as a file, says what
// reading them takes, and reads them with the progress on show. Closing
// it calls the reading off.
const CsvExportModal = ({
  account,
  activity,
  onClose,
}: {
  account: IAccount
  activity: PagedSource<ActivityLine>
  onClose: () => void
}): JSX.Element => {
  const { address, chainId } = account
  const publicClient = useAppSelector(selectWeb3PublicClient)

  const [index, setIndex] = useState<ChunkEntry[]>()
  const [hasIndexFailed, setHasIndexFailed] = useState(false)
  useEffect(() => {
    let isCurrent = true
    loadChunkIndex(activity)
      .then((entries) => isCurrent && setIndex(entries))
      .catch((error) => {
        captureException(error)
        if (isCurrent) setHasIndexFailed(true)
      })
    return () => {
      isCurrent = false
    }
  }, [activity])

  const [today] = useState(() => new Date())
  const [preset, setPreset] = useState<Preset | undefined>('month')
  const [from, setFrom] = useState(() =>
    toDay(new Date(today.getTime() - 30 * DAY_MS)),
  )
  const [to, setTo] = useState(() => toDay(today))

  // The days the account has activity on bound the choice.
  const span = useMemo(
    () => index && activitySpan(activity, index),
    [activity, index],
  )
  const firstDay = span ? toDay(new Date(span.from * 1000)) : undefined
  const lastDay = toDay(today)

  const choose = (id: Preset) => {
    const days = PRESETS.find((entry) => entry.id === id)?.days
    setPreset(id)
    setTo(lastDay)
    setFrom(
      days === undefined
        ? (firstDay ?? lastDay)
        : toDay(new Date(today.getTime() - days * DAY_MS)),
    )
  }

  const range = useMemo(() => toRange(from, to), [from, to])
  const plan = useMemo(
    () => (index && range ? planExport(activity, index, range) : undefined),
    [activity, index, range],
  )

  // How far the reading is, and how long the rest takes at the speed so
  // far.
  const [progress, setProgress] = useState<
    ExportProgress & { secondsLeft?: number }
  >()
  const [failure, setFailure] = useState<string>()
  const controller = useRef<AbortController>()
  // Leaving the dialog calls the reading off.
  useEffect(() => () => controller.current?.abort(), [])

  const isRunning = progress !== undefined
  const download = async () => {
    if (!plan || !range || !publicClient || isRunning) return
    const run = new AbortController()
    controller.current = run
    setFailure(undefined)
    const startedAt = Date.now()
    setProgress({ filesDone: 0, filesTotal: plan.files, lines: 0 })
    const parts = ['\uFEFF', CSV_HEADER_LINE]
    try {
      await runExport(activity, plan, range, {
        signal: run.signal,
        onProgress: (now) =>
          setProgress({
            ...now,
            ...(now.filesDone > 0 && {
              secondsLeft:
                ((now.filesTotal - now.filesDone) * (Date.now() - startedAt)) /
                now.filesDone /
                1000,
            }),
          }),
        onLines: async (lines) => {
          const rows = await getCsvFormattedHistory(
            chainId,
            publicClient,
            lines.map((line) => line.event),
          )
          if (rows.length > 0) parts.push(`\n${csvLines(rows).join('\n')}`)
        },
      })
      const days = preset === 'all' ? '' : `${from}_${to}--`
      save(
        parts,
        `0xSplits--export--${address}--network_${chainId}--${days}${new Date().toISOString()}.csv`,
      )
      onClose()
    } catch (error) {
      if (run.signal.aborted) return
      // What is still under way is of no use any more.
      run.abort()
      captureException(error)
      setFailure(`The download stopped: ${reasonOf(error)}. No file was saved.`)
      setProgress(undefined)
    }
  }

  const cancel = () => {
    controller.current?.abort()
    setProgress(undefined)
  }

  const filled = progress
    ? Math.min(100, (100 * progress.filesDone) / (progress.filesTotal || 1))
    : 0
  return (
    <Modal onClose={onClose}>
      <div className="flex min-h-screen items-center justify-center">
        <Dialog.Overlay className="fixed inset-0 z-40" />
        <div className="z-50 mx-2 w-full max-w-sm space-y-6 rounded-lg border border-gray-200 bg-white p-4 md:mx-auto md:p-5 dark:border-white/10 dark:bg-black">
          <Dialog.Title className="flex items-center justify-between text-sm font-medium">
            <div>Download CSV</div>
            <button
              onClick={onClose}
              className="opacity-50 transition hover:opacity-100 focus:outline-none"
            >
              <XMarkIcon className="size-5" />
            </button>
          </Dialog.Title>

          <div className="space-y-3">
            <div className="flex items-center gap-2">
              {PRESETS.map(({ id, label }) => (
                <Button
                  key={id}
                  size="xs"
                  variant={preset === id ? 'default' : 'secondary'}
                  isDisabled={isRunning}
                  onClick={() => choose(id)}
                >
                  {label}
                </Button>
              ))}
            </div>
            <div className="grid grid-cols-2 gap-2">
              <label className="space-y-1.5">
                <div className="text-xs">From</div>
                <input
                  type="date"
                  value={from}
                  min={firstDay}
                  max={to}
                  disabled={isRunning}
                  onChange={(event) => {
                    setPreset(undefined)
                    setFrom(event.target.value)
                  }}
                  className={DATE_INPUT}
                />
              </label>
              <label className="space-y-1.5">
                <div className="text-xs">To</div>
                <input
                  type="date"
                  value={to}
                  min={from}
                  max={lastDay}
                  disabled={isRunning}
                  onChange={(event) => {
                    setPreset(undefined)
                    setTo(event.target.value)
                  }}
                  className={DATE_INPUT}
                />
              </label>
            </div>
          </div>

          {progress ? (
            <div className="space-y-2">
              <div className="h-1.5 overflow-hidden rounded-full bg-gray-200 dark:bg-gray-700">
                <div
                  className="h-full rounded-full bg-gray-900 transition-all dark:bg-gray-300"
                  style={{ width: `${filled}%` }}
                />
              </div>
              <div className="text-xs/5 text-gray-500 dark:text-gray-400">
                {progress.filesDone.toLocaleString()} of{' '}
                {progress.filesTotal.toLocaleString()} files,{' '}
                {progress.lines.toLocaleString()} lines
                {progress.secondsLeft !== undefined &&
                  progress.filesDone < progress.filesTotal &&
                  `, about ${duration(progress.secondsLeft)} left`}
              </div>
            </div>
          ) : (
            <div
              className={cn('text-xs/5 text-gray-500 dark:text-gray-400', {
                'text-red-500 dark:text-red-400': failure || hasIndexFailed,
              })}
            >
              {failure ??
                (hasIndexFailed
                  ? 'The activity could not be loaded. Try again.'
                  : !range
                    ? 'Choose a first and a last day.'
                    : !plan
                      ? 'Loading...'
                      : plan.lines === 0
                        ? 'No activity in these days: the file would have 0 lines.'
                        : estimateOf(plan))}
            </div>
          )}

          <div className="flex justify-end gap-2">
            <Button
              size="xs"
              variant="secondary"
              onClick={isRunning ? cancel : onClose}
            >
              Cancel
            </Button>
            <Button
              size="xs"
              isDisabled={
                isRunning || !plan || plan.lines === 0 || !publicClient
              }
              onClick={download}
            >
              Download
            </Button>
          </div>
        </div>
      </div>
    </Modal>
  )
}

export default CsvExportModal
