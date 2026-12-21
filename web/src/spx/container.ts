// The SPX container: a 16-byte header followed by frames. Specified in
// docs/format.md section 2; the Go package `spx` is the reference.

export const KIND_HEAD = 1
export const KIND_SEALED = 2
export const KIND_REGISTRY = 4

export const STREAM_DIR = 0
export const STREAM_STATE = 1
export const STREAM_REL = 2
export const STREAM_EVT = 3
export const STREAM_TOKENS = 5
export const STREAM_FEED = 7

const CODEC_NONE = 0
const CODEC_DEFLATE = 1

const HEADER_SIZE = 16
// stream, codec and CRC: the part of a frame its length counts besides the
// payload.
const FRAME_HEADER_SIZE = 6

export class FormatError extends Error {
  constructor(message: string) {
    super(`SPX: ${message}`)
    this.name = 'FormatError'
  }
}

export type Frame = {
  stream: number
  codec: number
  // As stored, that is, compressed if the codec says so.
  payload: Uint8Array
}

export type Container = {
  kind: number
  version: number
  lastBatch: bigint
  frames: Frame[]
}

const CRC_TABLE = (() => {
  const table = new Uint32Array(256)
  for (let n = 0; n < 256; n++) {
    let c = n
    for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1
    table[n] = c >>> 0
  }
  return table
})()

// CRC-32 (IEEE), as in zlib and Go's hash/crc32.
export const crc32 = (bytes: Uint8Array): number => {
  let crc = 0xffffffff
  for (let i = 0; i < bytes.length; i++) {
    crc = CRC_TABLE[(crc ^ bytes[i]) & 0xff] ^ (crc >>> 8)
  }
  return (crc ^ 0xffffffff) >>> 0
}

// Splits an object into its frames and checks every frame's CRC. Payloads
// are not decompressed here, so a frame of a stream the caller does not know
// costs nothing, whatever its codec.
export const parseContainer = (bytes: Uint8Array): Container => {
  if (bytes.length < HEADER_SIZE) throw new FormatError('object too short')
  if (
    bytes[0] !== 0x53 || // S
    bytes[1] !== 0x50 || // P
    bytes[2] !== 0x58 || // X
    bytes[3] !== 0x31 // 1
  ) {
    throw new FormatError('bad magic')
  }

  const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength)
  const container: Container = {
    kind: bytes[4],
    version: bytes[5],
    lastBatch: view.getBigUint64(8, true),
    frames: [],
  }

  let offset = HEADER_SIZE
  while (offset < bytes.length) {
    if (offset + 4 > bytes.length) throw new FormatError('truncated frame')
    const length = view.getUint32(offset, true)
    const end = offset + 4 + length
    if (length < FRAME_HEADER_SIZE || end > bytes.length) {
      throw new FormatError('truncated frame')
    }

    const payload = bytes.subarray(offset + 4 + FRAME_HEADER_SIZE, end)
    if (crc32(payload) !== view.getUint32(offset + 6, true)) {
      throw new FormatError('frame checksum mismatch')
    }

    container.frames.push({
      stream: bytes[offset + 4],
      codec: bytes[offset + 5],
      payload,
    })
    offset = end
  }

  return container
}

const inflateRaw = async (payload: Uint8Array): Promise<Uint8Array> => {
  const stream = new Blob([payload as BlobPart])
    .stream()
    .pipeThrough(new DecompressionStream('deflate-raw'))
  try {
    return new Uint8Array(await new Response(stream).arrayBuffer())
  } catch {
    throw new FormatError('frame does not inflate')
  }
}

// Returns the records of a frame: the payload after decompression is a
// sequence of records, each prefixed by its length as an unsigned varint.
export const frameRecords = async (frame: Frame): Promise<Uint8Array[]> => {
  let data: Uint8Array
  if (frame.codec === CODEC_NONE) data = frame.payload
  else if (frame.codec === CODEC_DEFLATE) data = await inflateRaw(frame.payload)
  else throw new FormatError(`unknown codec ${frame.codec}`)

  const records: Uint8Array[] = []
  let offset = 0
  while (offset < data.length) {
    let length = 0
    let shift = 0
    for (;;) {
      if (offset >= data.length || shift > 28) {
        throw new FormatError('bad record length')
      }
      const byte = data[offset++]
      length += (byte & 0x7f) * 2 ** shift
      if (byte < 0x80) break
      shift += 7
    }
    if (offset + length > data.length) throw new FormatError('truncated record')
    records.push(data.subarray(offset, offset + length))
    offset += length
  }

  return records
}

// Decodes all records of one stream of a container, in order.
export const streamRecords = async <T>(
  container: Container,
  stream: number,
  decode: (record: Uint8Array) => T,
): Promise<T[]> => {
  const frames = container.frames.filter((frame) => frame.stream === stream)
  const decoded = await Promise.all(frames.map(frameRecords))
  return decoded.flat().map(decode)
}
