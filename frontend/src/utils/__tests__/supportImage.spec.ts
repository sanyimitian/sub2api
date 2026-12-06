import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { prepareSupportImage, SUPPORT_COMPRESS_IMAGE_BYTES, SUPPORT_MAX_IMAGE_BYTES } from '../supportImage'

const MB = 1024 * 1024
let width = 2560, height = 1440, decodeOK = true
let outputs: Array<{ size: number; type?: string } | null> = []
let canvas: HTMLCanvasElement
let draw: ReturnType<typeof vi.fn>, encode: ReturnType<typeof vi.fn>
const makeFile = (size: number, type = 'image/png') => new File([new Uint8Array(size)], 'screen.png', { type })

beforeEach(() => {
  width = 2560; height = 1440; decodeOK = true; outputs = []
  vi.stubGlobal('Image', class {
    naturalWidth = width; naturalHeight = height
    onload: (() => void) | null = null; onerror: (() => void) | null = null
    set src(value: string) { if (value) queueMicrotask(() => { if (decodeOK) this.onload?.(); else this.onerror?.() }) }
  })
  Object.defineProperty(URL, 'createObjectURL', { configurable: true, value: vi.fn(() => 'blob:source') })
  Object.defineProperty(URL, 'revokeObjectURL', { configurable: true, value: vi.fn() })
  const createElement = document.createElement.bind(document)
  draw = vi.fn()
  encode = vi.fn((callback: BlobCallback, mime: string) => {
    const output = outputs.shift()
    callback(output ? new Blob([new Uint8Array(output.size)], { type: output.type || mime }) : null)
  })
  vi.spyOn(document, 'createElement').mockImplementation((tag: string) => {
    if (tag !== 'canvas') return createElement(tag)
    canvas = createElement('canvas')
    vi.spyOn(canvas, 'getContext').mockReturnValue({ drawImage: draw } as unknown as CanvasRenderingContext2D)
    vi.spyOn(canvas, 'toBlob').mockImplementation(encode)
    return canvas
  })
})
afterEach(() => { vi.unstubAllGlobals(); vi.restoreAllMocks() })

describe('support screenshot preparation', () => {
  it('keeps images through exactly 3 MiB unchanged and rejects unsupported files', async () => {
    const source = makeFile(SUPPORT_COMPRESS_IMAGE_BYTES)
    expect(await prepareSupportImage(source)).toBe(source)
    expect(URL.createObjectURL).not.toHaveBeenCalled()
    await expect(prepareSupportImage(makeFile(100, 'image/svg+xml'))).rejects.toMatchObject({ code: 'invalidImage' })
    await expect(prepareSupportImage(makeFile(0))).rejects.toMatchObject({ code: 'invalidImage' })
  })
  it('tries lossless compression immediately above 3 MiB, keeping dimensions and releasing resources', async () => {
    outputs = [{ size: 2 * MB }]
    draw.mockImplementation(() => { expect(canvas.width).toBe(2560); expect(canvas.height).toBe(1440) })
    const result = await prepareSupportImage(makeFile(SUPPORT_COMPRESS_IMAGE_BYTES + 1))
    expect(result.size).toBe(2 * MB); expect(result.type).toBe('image/png')
    expect(encode).toHaveBeenCalledOnce(); expect(encode.mock.calls[0][1]).toBe('image/png')
    expect(draw).toHaveBeenCalledWith(expect.anything(), 0, 0)
    expect(URL.revokeObjectURL).toHaveBeenCalledWith('blob:source')
    expect(canvas.width).toBe(0); expect(canvas.height).toBe(0)
  })
  it('accepts an originally oversized image after moderate compression, stopping at the first fitting quality', async () => {
    outputs = [{ size: 7 * MB }, { size: 6 * MB }, { size: SUPPORT_MAX_IMAGE_BYTES }]
    const result = await prepareSupportImage(makeFile(8 * MB))
    expect(result.type).toBe('image/webp'); expect(result.name).toBe('screen.webp'); expect(result.size).toBe(SUPPORT_MAX_IMAGE_BYTES)
    expect(encode.mock.calls.map(call => call[2])).toEqual([undefined, 0.95, 0.92])
    expect(draw).toHaveBeenCalledOnce()
  })
  it('rejects images still over 5 MiB without reducing resolution or quality below 0.90', async () => {
    outputs = [{ size: 9 * MB }, { size: 8 * MB }, { size: 7 * MB }, { size: SUPPORT_MAX_IMAGE_BYTES + 1 }]
    await expect(prepareSupportImage(makeFile(10 * MB))).rejects.toMatchObject({ code: 'imageTooLarge' })
    expect(encode.mock.calls.map(call => call[2])).toEqual([undefined, 0.95, 0.92, 0.90])
    expect(draw).toHaveBeenCalledOnce(); expect(URL.revokeObjectURL).toHaveBeenCalled()
  })
  it('keeps an original within 5 MiB when encoding cannot make it smaller', async () => {
    const source = makeFile(4 * MB)
    outputs = [{ size: 5 * MB }, { size: 5 * MB }, { size: 5 * MB }, null]
    expect(await prepareSupportImage(source)).toBe(source)
  })
  it('does not mislabel unsupported WebP fallback or accept failed encodes', async () => {
    outputs = [null, { size: MB, type: 'image/png' }, null, null]
    await expect(prepareSupportImage(makeFile(6 * MB))).rejects.toMatchObject({ code: 'imageTooLarge' })
  })
  it('rejects corrupt images and oversized dimensions before drawing to a canvas', async () => {
    decodeOK = false
    await expect(prepareSupportImage(makeFile(4 * MB))).rejects.toMatchObject({ code: 'invalidImage' })
    decodeOK = true; width = 8193
    await expect(prepareSupportImage(makeFile(4 * MB))).rejects.toMatchObject({ code: 'imageDimensions' })
    width = 4000; height = 4000
    await expect(prepareSupportImage(makeFile(4 * MB))).rejects.toMatchObject({ code: 'imageDimensions' })
    expect(draw).not.toHaveBeenCalled()
  })
  it('aborts pending decoding and releases its source URL', async () => {
    const controller = new AbortController()
    const pending = prepareSupportImage(makeFile(4 * MB), controller.signal)
    controller.abort()
    await expect(pending).rejects.toMatchObject({ name: 'AbortError' })
    expect(draw).not.toHaveBeenCalled(); expect(URL.revokeObjectURL).toHaveBeenCalledWith('blob:source')
  })
})
