// Private, bounded, memory-only cache. Changing authentication sessions discards
// both cached content and responses that were started in an earlier session.
let session: string | null = null
let revision = 0
let bytes = 0
const entries = new Map<string, { value: unknown; size: number; expires: number }>()
const pending = new Map<string, Promise<Blob>>()
const budget = 32 * 1048576

export function clearDrawingCache() {
  revision++
  entries.clear(); pending.clear(); bytes = 0
}
export function drawingCacheScope(): number {
  const current = localStorage.getItem('auth_token')
  if (current !== session) { clearDrawingCache(); session = current }
  return revision
}
export function readDrawingCache<T>(key: string): T | undefined {
  drawingCacheScope()
  if (!session) return undefined
  const entry = entries.get(key)
  if (!entry) return undefined
  if (entry.expires < Date.now()) { entries.delete(key); bytes -= entry.size; return undefined }
  entries.delete(key); entries.set(key, entry)
  return entry.value as T
}
export function writeDrawingCache<T>(key: string, value: T, scope = drawingCacheScope()): T {
  if (scope !== drawingCacheScope() || !session) return value
  const size = value instanceof Blob ? value.size : JSON.stringify(value).length * 2
  const previous = entries.get(key)
  if (previous) { entries.delete(key); bytes -= previous.size }
  if (size > budget) return value
  entries.set(key, { value, size, expires: Date.now() + 10 * 60 * 1000 }); bytes += size
  while (bytes > budget || entries.size > 256) {
    const oldest = entries.entries().next().value!
    bytes -= oldest[1].size; entries.delete(oldest[0])
  }
  return value
}
export function invalidateDrawingCache(prefixes: string[]) {
  drawingCacheScope(); revision++
  for (const key of pending.keys()) {
    if (prefixes.some(prefix => key.startsWith(prefix))) pending.delete(key)
  }
  for (const [key, entry] of entries) {
    if (prefixes.some(prefix => key.startsWith(prefix))) { entries.delete(key); bytes -= entry.size }
  }
}
export async function cachedDrawingBlob(key: string, fetch: () => Promise<Blob>): Promise<Blob> {
  const cached = readDrawingCache<Blob>(key)
  if (cached) return cached
  const existing = pending.get(key)
  if (existing) return existing
  const request: Promise<Blob> = fetch().then(value => {
    drawingCacheScope()
    // Account changes clear all pending entries; selective deletion only clears
    // affected images. Other in-flight downloads can still finish normally.
    if (pending.get(key) !== request) throw new Error('Drawing session changed')
    return writeDrawingCache(key, value)
  })
  pending.set(key, request)
  try { return await request } finally { if (pending.get(key) === request) pending.delete(key) }
}
