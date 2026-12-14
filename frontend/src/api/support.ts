import { apiClient } from './client'

export interface SupportMessage {
  id: number
  from_admin: boolean
  admin_sender?: { id: number; email?: string }
  text: string
  has_image: boolean
  image_id: string
  created_at: string
}
export interface SupportConversation { user_id: number; email: string; last_message_id: number; last_message_at: string; preview: string; has_image: boolean; unread: number }
export interface SupportPage { items: SupportMessage[]; has_more: boolean }
export interface SupportInbox { items: SupportConversation[]; has_more: boolean }
export interface SupportUnread { count: number; latest_id: number }
export interface SupportDraft { text: string; file?: File; retry?: { id: string; text: string; file?: File } }
export const SUPPORT_PRESENCE_INTERVAL_MS = 2 * 60 * 1000
const root = (admin: boolean) => admin ? '/admin/support' : '/support'
const thread = (admin: boolean, user: number) => admin ? `${root(true)}/conversations/${user}` : root(false)

export const supportAPI = {
  unread: async (admin: boolean, signal?: AbortSignal, heartbeat = false) => (await apiClient.get<SupportUnread>(`${root(admin)}/unread`, {
    signal, params: !admin && heartbeat ? { heartbeat: 1 } : undefined,
  })).data,
  presence: async (user: number, signal?: AbortSignal) => (await apiClient.get<{ online: boolean | null }>(`${thread(true, user)}/presence`, { signal })).data,
  inbox: async (offset = 0, signal?: AbortSignal) => (await apiClient.get<SupportInbox>('/admin/support/conversations', { params: { offset }, signal })).data,
  messages: async (admin: boolean, user: number, params: { before?: number; after?: number } = {}, signal?: AbortSignal) => (await apiClient.get<SupportPage>(`${thread(admin, user)}/messages`, { params, signal })).data,
  read: async (admin: boolean, user: number, through: number, signal?: AbortSignal) => apiClient.post(`${thread(admin, user)}/read`, { through }, { signal }),
  send: async (admin: boolean, user: number, request_id: string, text: string, file?: File, signal?: AbortSignal) => {
    if (file) {
      const form = new FormData()
      form.append('request_id', request_id); form.append('text', text); form.append('image', file)
      return (await apiClient.post<SupportMessage>(`${thread(admin, user)}/images`, form, { signal, headers: { 'Content-Type': undefined } })).data
    }
    return (await apiClient.post<SupportMessage>(`${thread(admin, user)}/messages`, { request_id, text }, { signal })).data
  },
  image: async (admin: boolean, id: string, signal?: AbortSignal) => (await apiClient.get<Blob>(`${root(admin)}/images/${id}`, { responseType: 'blob', signal })).data,
}
export function supportError(error: unknown): string { return (error as { message?: string })?.message || String(error) }
export function supportRequestID(): string {
  if (globalThis.crypto.randomUUID) return globalThis.crypto.randomUUID()
  // getRandomValues also works on HTTP intranet deployments, unlike randomUUID.
  const bytes = globalThis.crypto.getRandomValues(new Uint8Array(16))
  bytes[6] = (bytes[6] & 15) | 64; bytes[8] = (bytes[8] & 63) | 128
  const hex = Array.from(bytes, b => b.toString(16).padStart(2, '0')).join('')
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`
}

// Visible thumbnails share two download slots; opening history never bursts
// dozens of authenticated image requests at the server at once.
let imageLoads = 0
const imageWaiters: Array<() => void> = []
export async function loadSupportImage(admin: boolean, id: string, signal: AbortSignal): Promise<Blob> {
  if (imageLoads >= 2) await new Promise<void>(resolve => imageWaiters.push(resolve))
  else imageLoads++
  try {
    if (signal.aborted) throw new DOMException('Aborted', 'AbortError')
    return await supportAPI.image(admin, id, signal)
  } finally {
    const next = imageWaiters.shift()
    if (next) next(); else imageLoads--
  }
}
