<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { supportAPI, supportError, supportRequestID, type SupportDraft, type SupportMessage } from '@/api/support'
import { prepareSupportImage, SupportImageError } from '@/utils/supportImage'
import { clipboardImages } from '@/utils/clipboardImages'
import ImageAttachment from '@/components/common/ImageAttachment.vue'
import SupportImage from './SupportImage.vue'

const props = defineProps<{ admin: boolean; user: number; active: boolean; initialDraft?: SupportDraft }>()
const emit = defineEmits<{ changed: []; draft: [user: number, draft: SupportDraft] }>()
const { t } = useI18n()
const messages = ref<SupportMessage[]>([])
const draft = ref(props.initialDraft?.text || '')
const file = ref<File | undefined>(props.initialDraft?.file)
const filePreview = ref(file.value ? URL.createObjectURL(file.value) : '')
const input = ref<HTMLInputElement>()
const scroller = ref<HTMLElement>()
const loading = ref(false)
const sending = ref(false)
const preparing = ref(false)
const hasMore = ref(false)
const ready = ref(false)
const error = ref('')
const historyError = ref('')
const controller = new AbortController()
let poll: ReturnType<typeof setTimeout> | undefined
let fetching = false
let readThrough = 0
let newestFetched = 0
let retry = props.initialDraft?.retry
let acknowledging = false
const canSend = computed(() => ready.value && !sending.value && !preparing.value && (!!draft.value.trim() || !!file.value) && [...draft.value].length <= 4000)
function replyAuthor(message: SupportMessage) {
  const sender = message.admin_sender
  if (!sender) return t('support.unknownAdmin')
  return sender.email || t('support.adminById', { id: sender.id })
}
function visible() { return !controller.signal.aborted && props.active && document.visibilityState !== 'hidden' }
function nearBottom() { const e = scroller.value; return !e || e.scrollHeight - e.scrollTop - e.clientHeight < 100 }
async function bottom() { await nextTick(); const e = scroller.value; if (e) e.scrollTop = e.scrollHeight }
function merge(incoming: SupportMessage[]) {
  const all = new Map(messages.value.map(m => [m.id, m]))
  incoming.forEach(m => all.set(m.id, m))
  messages.value = [...all.values()].sort((a, b) => a.id - b.id)
}
async function acknowledge() {
  if (acknowledging || !visible() || !nearBottom()) return
  const through = Math.min(messages.value.at(-1)?.id || 0, newestFetched)
  if (through <= readThrough) return
  acknowledging = true
  try {
    await supportAPI.read(props.admin, props.user, through, controller.signal)
    if (!controller.signal.aborted) { readThrough = Math.max(readThrough, through); emit('changed') }
  } finally { acknowledging = false }
}
async function refresh() {
  if (fetching || loading.value || !visible()) return
  fetching = true
  if (!ready.value) loading.value = true
  try {
    const stick = nearBottom()
    const page = await supportAPI.messages(props.admin, props.user, newestFetched ? { after: newestFetched } : {}, controller.signal)
    if (controller.signal.aborted) return
    merge(page.items)
    if (!ready.value) hasMore.value = page.has_more
    newestFetched = Math.max(newestFetched, ...page.items.map(m => m.id), 0)
    ready.value = true
    historyError.value = ''
    if (stick) await bottom()
    await acknowledge()
  } catch (e) { if (!controller.signal.aborted) historyError.value = supportError(e) }
  finally { fetching = false; loading.value = false }
}
function schedule() {
  clearTimeout(poll)
  if (visible()) poll = setTimeout(async () => { await refresh(); schedule() }, 3000)
}
function activate() { clearTimeout(poll); if (visible()) void refresh().finally(schedule) }
watch(() => props.active, activate)
async function older() {
  if (loading.value || fetching || !messages.value.length) return
  loading.value = true
  const height = scroller.value?.scrollHeight || 0
  const top = scroller.value?.scrollTop || 0
  try {
    const page = await supportAPI.messages(props.admin, props.user, { before: messages.value[0].id }, controller.signal)
    if (controller.signal.aborted) return
    merge(page.items); hasMore.value = page.has_more; historyError.value = ''
    await nextTick(); if (scroller.value) scroller.value.scrollTop = top + scroller.value.scrollHeight - height
  } catch (e) { if (!controller.signal.aborted) historyError.value = supportError(e) }
  finally { loading.value = false }
}
function clearFile() {
  file.value = undefined
  if (filePreview.value) URL.revokeObjectURL(filePreview.value)
  filePreview.value = ''
  if (input.value) input.value.value = ''
}
async function selectFile(selected?: File) {
  if (!selected || sending.value || preparing.value) return
  preparing.value = true; error.value = ''
  if (input.value) input.value.value = ''
  try {
    const prepared = await prepareSupportImage(selected, controller.signal)
    if (controller.signal.aborted) return
    const preview = URL.createObjectURL(prepared)
    clearFile()
    file.value = prepared; filePreview.value = preview
  } catch (e) {
    if (!controller.signal.aborted) error.value = t(`support.${e instanceof SupportImageError ? e.code : 'invalidImage'}`)
  } finally { preparing.value = false }
}
function paste(e: ClipboardEvent) {
  if (sending.value || preparing.value) return
  const images = clipboardImages(e.clipboardData)
  if (images.length) { e.preventDefault(); void selectFile(images[0]) }
}
async function send() {
  if (!canSend.value) return
  const text = draft.value.trim()
  sending.value = true; error.value = ''
  try {
    if (!retry || retry.text !== text || retry.file !== file.value) retry = { id: supportRequestID(), text, file: file.value }
    const m = await supportAPI.send(props.admin, props.user, retry.id, text, file.value, controller.signal)
    if (controller.signal.aborted) return
    merge([m]); draft.value = ''; clearFile(); retry = undefined
    // Keep the fetch cursor separate from the send result: messages sent by the
    // other side during this request must still be fetched on the next poll.
    await bottom(); emit('changed'); await refresh()
  } catch (e) { if (!controller.signal.aborted) error.value = supportError(e) }
  finally { sending.value = false }
}
function enter(e: KeyboardEvent) { if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) { e.preventDefault(); void send() } }
function onScroll() { void acknowledge().catch(() => {}) }
onMounted(() => { activate(); document.addEventListener('visibilitychange', activate) })
onBeforeUnmount(() => {
  emit('draft', props.user, { text: draft.value, file: file.value, retry })
  controller.abort(); clearTimeout(poll); clearFile(); document.removeEventListener('visibilitychange', activate)
})
</script>
<template>
  <div class="support-thread">
    <div ref="scroller" class="support-messages" role="log" :aria-label="t('support.history')" aria-live="polite" @scroll.passive="onScroll">
      <button v-if="hasMore" type="button" class="support-older" :disabled="loading" @click="older">{{ t('support.older') }}</button>
      <p v-if="loading && !ready" class="support-empty">{{ t('support.loading') }}</p>
      <p v-else-if="ready && !messages.length" class="support-empty">{{ t('support.welcome') }}</p>
      <article v-for="message in messages" :key="message.id" class="support-message" :class="{ mine: message.from_admin === admin }">
        <div class="support-bubble">
          <p v-if="message.text" class="support-message-text">{{ message.text }}</p>
          <SupportImage v-if="message.image_id" :key="message.image_id" :id="message.image_id" :admin="admin" />
          <p v-else-if="message.has_image" class="support-expired">{{ t('support.expired') }}</p>
        </div>
        <div class="support-message-meta">
          <span v-if="admin && message.from_admin" class="support-reply-author">
            {{ t('support.repliedBy', { name: replyAuthor(message) }) }}
          </span>
          <time :datetime="message.created_at">{{ new Date(message.created_at).toLocaleString() }}</time>
        </div>
      </article>
    </div>
    <div v-if="error || historyError" class="support-error" role="alert">{{ error || historyError }} <button v-if="!ready" type="button" class="underline" @click="refresh">{{ t('support.retry') }}</button></div>
    <form class="support-compose" @submit.prevent="send" @paste="paste">
      <p v-if="preparing" class="support-preparing" role="status">{{ t('support.preparingImage') }}</p>
      <div v-if="file" class="support-file"><ImageAttachment :src="filePreview" :name="file.name" :preview-label="t('support.preview')" :remove-label="t('support.removeImage')" :remove-disabled="sending || preparing" @remove="clearFile" /><span>{{ file.name }}</span></div>
      <textarea v-model="draft" :disabled="sending" :aria-label="t('support.message')" :placeholder="t('support.placeholder')" rows="2" maxlength="8000" @keydown="enter"></textarea>
      <div class="support-tools">
        <input ref="input" type="file" accept="image/png,image/jpeg,image/webp" class="hidden" :disabled="sending || preparing" @change="selectFile(($event.target as HTMLInputElement).files?.[0])" />
        <button type="button" :disabled="sending || preparing" class="support-attach" @click="input?.click()"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" aria-hidden="true"><rect x="3" y="3" width="18" height="18" rx="4"/><circle cx="8" cy="8" r="1.5"/><path d="m4 17 5-5 4 4 3-3 5 5"/></svg>{{ t('support.image') }}</button>
        <span class="support-counter" :class="{ invalid: [...draft].length > 4000 }">{{ [...draft].length }}/4000</span>
        <button type="submit" class="support-send" :disabled="!canSend">{{ t(sending ? 'support.sending' : 'support.send') }}</button>
      </div>
    </form>
  </div>
</template>
<style scoped>
.support-thread { display:flex; flex-direction:column; min-height:0; height:100%; }
.support-messages { flex:1; min-height:0; overflow-y:auto; overscroll-behavior:contain; padding:18px; background:var(--support-bg,#f4f9fe); }
.support-older { display:block; margin:0 auto 16px; color:var(--support-accent-link,#32698f); font-size:12px; }
.support-empty { text-align:center; font-size:13px; color:var(--support-muted,#63768a); padding:40px 10px; line-height:1.8; }
.support-message { display:flex; flex-direction:column; align-items:flex-start; margin:0 0 16px; }
.support-message.mine { align-items:flex-end; }
.support-bubble { max-width:90%; padding:11px 14px; border-radius:14px 14px 14px 3px; background:var(--support-card,#ffffff); border:1px solid var(--support-line,#dfeaf4); }
.mine .support-bubble { background:var(--support-accent,#b9dcf8); color:var(--support-accent-ink,#285777); border-color:var(--support-accent,#b9dcf8); border-radius:14px 14px 3px 14px; }
.support-message-text { white-space:pre-wrap; overflow-wrap:anywhere; font-size:14px; line-height:1.65; }
.support-message-meta { display:flex; flex-wrap:wrap; align-items:baseline; gap:2px 8px; max-width:100%; margin-top:5px; font-size:10px; color:var(--support-muted,#63768a); }
.mine .support-message-meta { justify-content:flex-end; text-align:right; }
.support-reply-author { overflow-wrap:anywhere; font-size:11px; font-weight:500; color:var(--support-accent-link,#32698f); }
.support-expired { opacity:.65; font-size:12px; }
.support-error { font-size:12px; padding:8px 12px; color:#dc2626; background:#fef2f2; }
.support-compose { padding:10px 14px 14px; border-top:1px solid var(--support-line,#dfeaf4); }
.support-preparing { font-size:12px; color:var(--support-muted,#63768a); padding:4px 0 8px; }
textarea { width:100%; resize:none; border:0; outline:none; background:transparent; color:var(--support-text,#293b4b); font-size:14px; line-height:1.6; box-shadow:none; padding:4px 0; }
textarea::placeholder { color:var(--support-muted,#63768a); opacity:1; }
textarea:focus-visible { box-shadow:0 2px 0 var(--support-focus,#679bc2); }
.support-tools { display:flex; gap:10px; align-items:center; margin-top:8px; }
.support-attach { display:flex; gap:6px; align-items:center; font-size:12px; color:var(--support-muted,#63768a); }
.support-attach svg { width:19px; height:19px; }
.support-counter { margin-left:auto; font-size:10px; color:var(--support-muted,#63768a); }.support-counter.invalid { color:#dc2626; }
.support-send { color:var(--support-accent-ink,#285777); background:var(--support-accent,#b9dcf8); padding:8px 20px; border-radius:10px; font-size:13px; font-weight:600; }
.support-send:not(:disabled):hover { background:var(--support-accent-hover,#a8d2f4); }
button:disabled { opacity:.45; cursor:not-allowed; }
.support-file { display:flex; align-items:center; gap:12px; padding:8px 0 12px; font-size:12px; }.support-file span { overflow:hidden; text-overflow:ellipsis; white-space:nowrap; flex:1; }
</style>
