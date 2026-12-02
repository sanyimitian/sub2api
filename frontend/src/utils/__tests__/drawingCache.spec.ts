import { beforeEach, describe, expect, it, vi } from 'vitest'
import { cachedDrawingBlob, clearDrawingCache, drawingCacheScope, invalidateDrawingCache, readDrawingCache, writeDrawingCache } from '../drawingCache'

beforeEach(() => { clearDrawingCache(); localStorage.setItem('auth_token', 'user-one') })
describe('private drawing cache', () => {
  it('does not let an invalidated request replace or remove a newer download', async () => {
    let oldFinish!: (value: Blob) => void
    let newFinish!: (value: Blob) => void
    const old = cachedDrawingBlob('image:a:thumb', () => new Promise(resolve => { oldFinish = resolve })).catch(error => error)
    invalidateDrawingCache(['image:a:'])
    const fetch = vi.fn(() => new Promise<Blob>(resolve => { newFinish = resolve }))
    const current = cachedDrawingBlob('image:a:thumb', fetch)
    oldFinish(new Blob(['stale']))
    expect(await old).toBeInstanceOf(Error)
    expect(readDrawingCache('image:a:thumb')).toBeUndefined()
    const shared = cachedDrawingBlob('image:a:thumb', fetch)
    const image = new Blob(['current']); newFinish(image)
    expect(await current).toBe(image)
    expect(await shared).toBe(image)
    expect(fetch).toHaveBeenCalledOnce()
  })
  it('discards pending images when the entire cache is cleared without a token change', async () => {
    let finish!: (value: Blob) => void
    const pending = cachedDrawingBlob('image:a:thumb', () => new Promise(resolve => { finish = resolve })).catch(error => error)
    clearDrawingCache()
    finish(new Blob(['private']))
    expect(await pending).toBeInstanceOf(Error)
    expect(readDrawingCache('image:a:thumb')).toBeUndefined()
  })
  it('keeps unrelated in-flight downloads when another image is deleted', async () => {
    let finishA!: (value: Blob) => void
    const finishesB: Array<(value: Blob) => void> = []
    const a = cachedDrawingBlob('image:a:thumb', () => new Promise(resolve => { finishA = resolve }))
    const fetchB = vi.fn(() => new Promise<Blob>(resolve => { finishesB.push(resolve) }))
    const b = cachedDrawingBlob('image:b:thumb', fetchB)
    const outcomeA = a.catch(error => error)
    const outcomeB = b.catch(error => error)
    invalidateDrawingCache(['image:a:', 'gallery:', 'messages:'])
    const again = cachedDrawingBlob('image:b:thumb', fetchB)
    const outcomeAgain = again.catch(error => error)
    const imageB = new Blob(['b'])
    finishA(new Blob(['deleted'])); finishesB.forEach(finish => finish(imageB))
    expect(await outcomeB).toBe(imageB)
    expect(await outcomeAgain).toBe(imageB)
    expect(fetchB).toHaveBeenCalledOnce()
    expect(await outcomeA).toBeInstanceOf(Error)
    expect(readDrawingCache('image:a:thumb')).toBeUndefined()
    expect(readDrawingCache('image:b:thumb')).toBe(imageB)
  })
  it('shares in-flight downloads and cached thumbnails across remounts', async () => {
    const fetch = vi.fn(async () => new Blob(['image']))
    const [first, second] = await Promise.all([cachedDrawingBlob('image:a:thumb', fetch), cachedDrawingBlob('image:a:thumb', fetch)])
    expect(first).toBe(second)
    expect(await cachedDrawingBlob('image:a:thumb', fetch)).toBe(first)
    expect(fetch).toHaveBeenCalledOnce()
  })
  it('invalidates deleted images and history while retaining unrelated thumbnails', () => {
    writeDrawingCache('image:a:thumb', new Blob(['a'])); writeDrawingCache('image:b:thumb', new Blob(['b']))
    writeDrawingCache('messages:c:0', ['a'])
    invalidateDrawingCache(['image:a:', 'messages:', 'gallery:'])
    expect(readDrawingCache('image:a:thumb')).toBeUndefined(); expect(readDrawingCache('messages:c:0')).toBeUndefined()
    expect(readDrawingCache('image:b:thumb')).toBeDefined()
  })
  it('discards private data and late responses after account changes', async () => {
    writeDrawingCache('messages:c:0', ['private'])
    const oldScope = drawingCacheScope()
    let finish!: (value: Blob) => void
    const pending = cachedDrawingBlob('image:a:thumb', () => new Promise(resolve => { finish = resolve }))
    localStorage.setItem('auth_token', 'user-two')
    expect(readDrawingCache('messages:c:0')).toBeUndefined()
    writeDrawingCache('messages:c:0', ['late'], oldScope)
    expect(readDrawingCache('messages:c:0')).toBeUndefined()
    finish(new Blob(['private']))
    await expect(pending).rejects.toThrow('session changed')
    expect(readDrawingCache('image:a:thumb')).toBeUndefined()
  })
  it('bounds retained image bytes', () => {
    writeDrawingCache('image:a:full', new Blob([new Uint8Array(20 * 1048576)]))
    writeDrawingCache('image:b:full', new Blob([new Uint8Array(20 * 1048576)]))
    expect(readDrawingCache('image:a:full')).toBeUndefined(); expect(readDrawingCache('image:b:full')).toBeDefined()
  })
})
