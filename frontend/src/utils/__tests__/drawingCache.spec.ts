import { beforeEach, describe, expect, it, vi } from 'vitest'
import { cachedDrawingBlob, clearDrawingCache, drawingCacheScope, invalidateDrawingCache, readDrawingCache, writeDrawingCache } from '../drawingCache'

beforeEach(() => { clearDrawingCache(); localStorage.setItem('auth_token', 'user-one') })
describe('private drawing cache', () => {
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
