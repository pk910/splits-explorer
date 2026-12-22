// Helpers for tests: files of the store written the way the indexer writes
// them, and a store that is a map of them.

import {
  DescMessage,
  MessageInitShape,
  create,
  toBinary,
} from '@bufbuild/protobuf'
import { deflateRawSync } from 'node:zlib'

import { FORMAT_VERSION, Kind, setFetcher } from '~/data/file'

export const encodeFile = <S extends DescMessage>(
  kind: Kind<S>,
  message: MessageInitShape<S>,
): Uint8Array => {
  const body = deflateRawSync(
    toBinary(kind.schema, create(kind.schema, message)),
  )
  return Uint8Array.from([0x53, 0x58, kind.id, FORMAT_VERSION, ...body])
}

export const address = (byte: number): Uint8Array =>
  new Uint8Array(20).fill(byte)

// The address as the app writes it: 0x and the byte repeated.
export const addressText = (byte: number): `0x${string}` =>
  `0x${byte.toString(16).padStart(2, '0').repeat(20)}`

export const amount = (value: bigint): Uint8Array => {
  if (value === 0n) return new Uint8Array()
  const hex = value.toString(16)
  const even = hex.length % 2 ? `0${hex}` : hex
  return Uint8Array.from((even.match(/../g) ?? []).map((b) => parseInt(b, 16)))
}

// Serves `files` (by key) as the store and records the keys asked for, a
// part of a file as key@offset+length.
export const serveFiles = (files: {
  [key: string]: Uint8Array | string
}): string[] => {
  const requested: string[] = []
  setFetcher(async (key, range) => {
    requested.push(range ? `${key}@${range.offset}+${range.length}` : key)
    const file = files[key]
    if (file === undefined) return null
    const bytes =
      typeof file === 'string' ? new TextEncoder().encode(file) : file
    return range
      ? bytes.subarray(range.offset, range.offset + range.length)
      : bytes
  })
  return requested
}
