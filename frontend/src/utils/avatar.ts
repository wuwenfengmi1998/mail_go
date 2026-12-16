export const DEFAULT_AVATAR_URL_TEMPLATE =
  'https://www.gravatar.com/avatar/{hash}?s={size}&d=404'

const utf8Encoder = new TextEncoder()

export function normalizeAvatarEmail(email: string): string {
  return email.trim().toLowerCase()
}

function rotl(value: number, bits: number): number {
  return ((value << bits) | (value >>> (32 - bits))) >>> 0
}

const shifts = [
  7, 12, 17, 22, 7, 12, 17, 22, 7, 12, 17, 22, 7, 12, 17, 22,
  5, 9, 14, 20, 5, 9, 14, 20, 5, 9, 14, 20, 5, 9, 14, 20,
  4, 11, 16, 23, 4, 11, 16, 23, 4, 11, 16, 23, 4, 11, 16, 23,
  6, 10, 15, 21, 6, 10, 15, 21, 6, 10, 15, 21, 6, 10, 15, 21,
]

const kTable = Array.from({ length: 64 }, (_, index) =>
  Math.floor(Math.abs(Math.sin(index + 1)) * 0x100000000) >>> 0,
)

/** 计算字符串 UTF-8 编码的 MD5，返回 32 位小写十六进制字符串。 */
export function md5Hex(input: string): string {
  const bytes = utf8Encoder.encode(input)
  const bitLength = bytes.length * 8
  const paddedLength = (((bytes.length + 8) >>> 6) + 1) << 6
  const buffer = new Uint8Array(paddedLength)
  buffer.set(bytes)
  buffer[bytes.length] = 0x80
  const view = new DataView(buffer.buffer)
  view.setUint32(paddedLength - 8, bitLength >>> 0, true)
  view.setUint32(paddedLength - 4, Math.floor(bitLength / 0x100000000), true)

  let a0 = 0x67452301
  let b0 = 0xefcdab89
  let c0 = 0x98badcfe
  let d0 = 0x10325476
  const words = new Uint32Array(16)

  for (let offset = 0; offset < paddedLength; offset += 64) {
    for (let i = 0; i < 16; i++) {
      words[i] = view.getUint32(offset + i * 4, true)
    }
    let a = a0
    let b = b0
    let c = c0
    let d = d0
    for (let i = 0; i < 64; i++) {
      let f: number
      let g: number
      if (i < 16) {
        f = (b & c) | (~b & d)
        g = i
      } else if (i < 32) {
        f = (d & b) | (~d & c)
        g = (5 * i + 1) % 16
      } else if (i < 48) {
        f = b ^ c ^ d
        g = (3 * i + 5) % 16
      } else {
        f = c ^ (b | ~d)
        g = (7 * i) % 16
      }
      const sum = (a + (f >>> 0) + kTable[i]! + words[g]!) >>> 0
      const nextB = (b + rotl(sum, shifts[i]!)) >>> 0
      a = d
      d = c
      c = b
      b = nextB
    }
    a0 = (a0 + a) >>> 0
    b0 = (b0 + b) >>> 0
    c0 = (c0 + c) >>> 0
    d0 = (d0 + d) >>> 0
  }

  const wordToHex = (word: number): string => {
    let out = ''
    for (let i = 0; i < 4; i++) {
      out += ((word >>> (i * 8)) & 0xff).toString(16).padStart(2, '0')
    }
    return out
  }
  return wordToHex(a0) + wordToHex(b0) + wordToHex(c0) + wordToHex(d0)
}

/** 按后端一致的语义替换模板中的 {hash} / {email} / {size} 占位符。 */
export function renderAvatarUrl(template: string, email: string, size: number): string {
  const normalized = normalizeAvatarEmail(email)
  const hash = md5Hex(normalized)
  const encodedEmail = encodeURIComponent(normalized)
  const clampedSize = Math.max(16, Math.min(512, Math.round(size) || 96))
  return template
    .replaceAll('{hash}', hash)
    .replaceAll('{email}', encodedEmail)
    .replaceAll('{size}', String(clampedSize))
}
