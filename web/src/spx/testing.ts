// Test support only: writes SPX containers and serves them through a fake
// `fetch`. The real writer is the Go indexer.

import { crc32 } from '~/spx/container'

type FrameInput = {
  stream: number
  records: Uint8Array[]
  deflate?: boolean
  codec?: number
}

const concat = (parts: Uint8Array[]): Uint8Array => {
  const out = new Uint8Array(parts.reduce((sum, part) => sum + part.length, 0))
  let offset = 0
  parts.forEach((part) => {
    out.set(part, offset)
    offset += part.length
  })
  return out
}

const uvarint = (value: number): Uint8Array => {
  const bytes: number[] = []
  let rest = value
  while (rest >= 0x80) {
    bytes.push((rest & 0x7f) | 0x80)
    rest = Math.floor(rest / 128)
  }
  bytes.push(rest)
  return new Uint8Array(bytes)
}

const deflateRaw = async (data: Uint8Array): Promise<Uint8Array> => {
  const stream = new Blob([data as BlobPart])
    .stream()
    .pipeThrough(new CompressionStream('deflate-raw'))
  return new Uint8Array(await new Response(stream).arrayBuffer())
}

export const encodeContainer = async (
  kind: number,
  frames: FrameInput[],
): Promise<Uint8Array> => {
  const header = new Uint8Array(16)
  header.set([0x53, 0x50, 0x58, 0x31, kind, 1])

  const encoded = await Promise.all(
    frames.map(async (frame) => {
      const records = concat(
        frame.records.flatMap((record) => [uvarint(record.length), record]),
      )
      const payload = frame.deflate ? await deflateRaw(records) : records
      const head = new Uint8Array(10)
      const view = new DataView(head.buffer)
      view.setUint32(0, 6 + payload.length, true)
      head[4] = frame.stream
      head[5] = frame.codec ?? (frame.deflate ? 1 : 0)
      view.setUint32(6, crc32(payload), true)
      return concat([head, payload])
    }),
  )

  return concat([header, ...encoded])
}

export const fromHex = (hex: string): Uint8Array => {
  const clean = hex.replace(/^0x/, '').replace(/\s+/g, '')
  const out = new Uint8Array(clean.length / 2)
  for (let i = 0; i < out.length; i++) {
    out[i] = parseInt(clean.slice(2 * i, 2 * i + 2), 16)
  }
  return out
}

// Replaces the global fetch by one that serves `objects` (key -> bytes) under
// /v1/ and answers `missingStatus` for everything else. Returns the list of
// keys requested so far.
export const serveObjects = (
  objects: Map<string, Uint8Array>,
  missingStatus = 404,
): string[] => {
  const requested: string[] = []
  globalThis.fetch = (async (input: RequestInfo | URL) => {
    const key = String(input).replace(/^\/v1\//, '')
    requested.push(key)
    const body = objects.get(key)
    return body
      ? new Response(body as BodyInit, { status: 200 })
      : new Response('', { status: missingStatus })
  }) as typeof fetch
  return requested
}
