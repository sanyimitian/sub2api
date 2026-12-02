import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { drawingAPI } from '../drawing'
import { apiClient } from '../client'
import { clearDrawingCache, invalidateDrawingCache, readDrawingCache, writeDrawingCache } from '@/utils/drawingCache'

vi.mock('../client', () => ({ apiClient: { get: vi.fn() } }))

beforeEach(() => { clearDrawingCache(); localStorage.setItem('auth_token', 'drawing-api-test'); vi.resetAllMocks() })
afterEach(() => { clearDrawingCache(); localStorage.removeItem('auth_token') })

describe('drawing response cache', () => {
  const resources = [
    ['history', 'messages:chat:0', () => drawingAPI.messages('chat')],
    ['gallery', 'gallery::0', () => drawingAPI.gallery()],
    ['conversations', 'conversations:0', () => drawingAPI.conversations()],
  ] as const
  for (const [name, key, request] of resources) {
    it.each([
      ['older first', true, false], ['newer first', false, false],
      ['older first after newer failure', true, true], ['newer failure first', false, true],
    ])(`protects ${name} cache: %s`, async (_label, olderFirst, failNewer) => {
      const handles: Array<{ resolve: (response: { data: unknown[] }) => void; reject: (error: Error) => void }> = []
      vi.mocked(apiClient.get).mockImplementation(() => new Promise((resolve, reject) => { handles.push({ resolve, reject }) }))
      writeDrawingCache(key, ['baseline'])
      const old = request(), current = request().catch(error => error)
      const completeNew = () => failNewer ? handles[1].reject(new Error('New request failed')) : handles[1].resolve({ data: ['new'] })
      if (olderFirst) { handles[0].resolve({ data: ['old'] }); await old; completeNew() }
      else { completeNew(); await current; handles[0].resolve({ data: ['old'] }) }
      await Promise.all([old, current])
      expect(readDrawingCache(key)).toEqual(failNewer ? ['baseline'] : ['new'])
    })
  }
  it.each(['invalidation', 'account change'])('does not cache a late JSON response after %s', async action => {
    let finish!: (response: { data: unknown[] }) => void
    vi.mocked(apiClient.get).mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    const old = drawingAPI.messages('chat')
    if (action === 'invalidation') invalidateDrawingCache(['messages:'])
    else localStorage.setItem('auth_token', 'another-session')
    finish({ data: ['private old history'] }); await old
    expect(readDrawingCache('messages:chat:0')).toBeUndefined()
  })
  it('keeps the newest history response when an older request completes later', async () => {
    let finish!: (response: { data: unknown[] }) => void
    vi.mocked(apiClient.get).mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
      .mockResolvedValueOnce({ data: [{ id: 'current', status: 'completed' }] })
    const old = drawingAPI.messages('chat')
    await drawingAPI.messages('chat')
    finish({ data: [{ id: 'current', status: 'processing' }] }); await old
    expect(readDrawingCache('messages:chat:0')).toEqual([{ id: 'current', status: 'completed' }])
  })
})
