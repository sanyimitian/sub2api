import { apiClient } from './client'
import { cachedDrawingBlob, drawingCacheScope, invalidateDrawingCache, writeDrawingCache } from '@/utils/drawingCache'

export interface DrawingOptions {
  model: string
  ratio: string
  resolution: '1K' | '2K' | '4K'
  quality: 'auto' | 'high' | 'medium' | 'low'
  count: number
  custom_width: number
  custom_height: number
  output_format?: '' | 'png' | 'jpeg' | 'webp'
  background?: '' | 'auto' | 'opaque' | 'transparent'
}
export interface DrawingRequest {
  id: string
  conversation_id: string
  api_key_id: number
  mode: 'generate' | 'edit'
  prompt: string
  options: DrawingOptions
}
export interface DrawingConversation { id: string; title: string; updated_at: string }
export interface DrawingModel { id: string; protocol: 'images' | 'gemini' | 'grok'; ratios: string[]; resolutions: string[]; quality: boolean; legacy_size: boolean; output_formats?: string[]; backgrounds?: string[] }
export interface DrawingAsset {
  id: string; message_id: string; kind: 'generated' | 'reference'; content_type: string
  byte_size: number; width: number; height: number; prompt: string; model: string; created_at: string
}
export interface DrawingMessage {
  id: string; seq: number; request: DrawingRequest; model: string
  status: 'processing' | 'completed' | 'failed'; error: string; created_at: string; assets: DrawingAsset[]
}
export interface DrawingStorage { used_bytes: number; reserved_bytes: number; limit_bytes: number; per_image_reservation_bytes: number; disk_used_percent: number; generation_blocked: boolean; generation_block_reason: string }
export type DrawingTaskStatus = '' | DrawingMessage['status']
export interface DrawingTask extends DrawingMessage { conversation_title: string }
export interface DrawingTaskPage { items: DrawingTask[]; next_before: number }
const latestCacheRequests = new Map<string, symbol>()
async function remember<T>(key: string, fetch: () => Promise<T>): Promise<T> {
  const scope = drawingCacheScope()
  const request = Symbol()
  latestCacheRequests.set(key, request)
  try {
    const result = await fetch()
    if (latestCacheRequests.get(key) === request) writeDrawingCache(key, result, scope)
    return result
  } finally {
    if (latestCacheRequests.get(key) === request) latestCacheRequests.delete(key)
  }
}
export const drawingAPI = {
  conversations: (offset = 0) => remember(`conversations:${offset}`, async () => (await apiClient.get<DrawingConversation[]>('/drawing/conversations', { params: { offset } })).data),
  createConversation: async () => (await apiClient.post<DrawingConversation>('/drawing/conversations')).data,
  deleteConversation: async (id: string) => { const result = await apiClient.delete(`/drawing/conversations/${id}`); invalidateDrawingCache(['conversations:', `messages:${id}:`, 'selectedConversation']); return result },
  messages: (id: string, before = 0) => remember(`messages:${id}:${before}`, async () => (await apiClient.get<DrawingMessage[]>(`/drawing/conversations/${id}/messages`, { params: { before } })).data),
  tasks: async (status: DrawingTaskStatus = '', before = 0) => (await apiClient.get<DrawingTaskPage>('/drawing/tasks', { params: { status, before } })).data,
  models: async (api_key_id: number) => (await apiClient.get<DrawingModel[]>('/drawing/models', { params: { api_key_id } })).data,
  storage: async () => (await apiClient.get<DrawingStorage>('/drawing/storage')).data,
  generate: async (request: DrawingRequest, files: File[]) => {
    const form = new FormData()
    form.append('request', JSON.stringify(request))
    files.forEach(file => form.append('images', file))
    return (await apiClient.post<{ id: string }>('/drawing/generate', form, { timeout: 120000, headers: { 'Content-Type': undefined } })).data
  },
  gallery: (offset = 0, kind = '') => remember(`gallery:${kind}:${offset}`, async () => (await apiClient.get<DrawingAsset[]>('/drawing/gallery', { params: { offset, kind } })).data),
  deleteAssets: async (ids: string[]) => { const result = await apiClient.post('/drawing/gallery/delete', { ids }); invalidateDrawingCache(['gallery:', 'messages:', ...ids.map(id => `image:${id}:`)]); return result },
  image: (id: string, thumbnail = false) => cachedDrawingBlob(`image:${id}:${thumbnail ? 'thumb' : 'full'}`, async () => (await apiClient.get<Blob>(`/drawing/assets/${id}`, { params: thumbnail ? { variant: 'thumbnail' } : {}, responseType: 'blob' })).data),
  settings: async () => (await apiClient.get<{ storage_mb: number; enabled: boolean }>('/admin/drawing/settings')).data,
  saveSettings: async (storage_mb: number, enabled: boolean) => apiClient.put('/admin/drawing/settings', { storage_mb, enabled }),
}
export function drawingError(error: unknown): string {
  return (error as { message?: string })?.message || String(error)
}
export function formatDrawingBytes(value: number): string { return `${(value / 1048576).toFixed(1)} MB` }
export function validDrawingCustomRatio(o: DrawingOptions): boolean {
  return [o.custom_width, o.custom_height].every(value => Number.isInteger(value) && value >= 1 && value <= 20)
}
export function drawingDimensions(o: DrawingOptions): string {
  if (o.ratio === 'auto') return 'Auto'
  if (o.ratio === 'custom' && !validDrawingCustomRatio(o)) return '—'
  const [w, h] = o.ratio === 'custom' ? [o.custom_width, o.custom_height] : o.ratio.split(':').map(Number)
  if (!w || !h) return '—'
  const side = { '1K': 1024, '2K': 2048, '4K': 4096 }[o.resolution]
  const scale = side / Math.max(w, h)
  return `${Math.max(16, Math.round(w * scale / 16) * 16)} × ${Math.max(16, Math.round(h * scale / 16) * 16)}`
}
export function supportsDrawingOptions(model: DrawingModel, options: DrawingOptions): boolean {
  return model.ratios.includes(options.ratio) && model.resolutions.includes(options.resolution) && (model.quality || options.quality === 'auto')
    && (!options.output_format || !!model.output_formats?.includes(options.output_format))
    && (!options.background || !!model.backgrounds?.includes(options.background))
    && !(options.background === 'transparent' && options.output_format === 'jpeg')
}
