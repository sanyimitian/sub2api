<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '@/stores/auth'
import { useAppStore } from '@/stores/app'
import { SUPPORT_PRESENCE_INTERVAL_MS, supportAPI, supportError, type SupportConversation, type SupportDraft } from '@/api/support'
import SupportPresence from './SupportPresence.vue'
import SupportThread from './SupportThread.vue'

const { t } = useI18n()
const auth = useAuthStore()
const app = useAppStore()
const admin = computed(() => auth.isAdmin)
const opened = ref(false)
const unread = ref(0)
const conversations = ref<SupportConversation[]>([])
const selected = ref<SupportConversation>()
const inboxMore = ref(false)
const inboxLoading = ref(false)
const inboxError = ref('')
const fab = ref<HTMLButtonElement>()
const close = ref<HTMLButtonElement>()
const position = ref({ right: 24, bottom: 24 })
const controller = new AbortController()
// Drafts stay in memory only, and disappear when this account's widget unmounts.
const drafts = new Map<number, SupportDraft>()
function saveDraft(user: number, draft: SupportDraft) {
  if (draft.text || draft.file) drafts.set(user, draft); else drafts.delete(user)
}
let timer: ReturnType<typeof setTimeout> | undefined
let latestNotified = 0
let nextHeartbeat = 0
let refreshing = false
let unreadAgain = false
let inboxAgain = false
let inboxOffset = 0
let moved = false
let drag: { x: number; y: number; right: number; bottom: number; pointer: number } | undefined
const title = computed(() => admin.value ? t('support.inbox') : t('support.title'))
// Display-only schedule in Beijing time; this does not track agent presence.
const supportHour = new Intl.DateTimeFormat('en-GB', { timeZone: 'Asia/Shanghai', hour: '2-digit', hourCycle: 'h23' })
const withinWorkingHours = ref(Number(supportHour.format(Date.now())) >= 7)
let availabilityTimer: ReturnType<typeof setTimeout> | undefined
function refreshAvailability() {
  clearTimeout(availabilityTimer)
  const now = Date.now()
  withinWorkingHours.value = Number(supportHour.format(now)) >= 7
  if (!controller.signal.aborted && !admin.value && document.visibilityState !== 'hidden') {
    availabilityTimer = setTimeout(refreshAvailability, 60000 - now % 60000)
  }
}
function clampPosition() {
  position.value = { right: Math.max(8, Math.min(position.value.right, window.innerWidth - 144)), bottom: Math.max(8, Math.min(position.value.bottom, window.innerHeight - 64)) }
}
function down(e: PointerEvent) {
  if (e.button !== 0) return
  moved = false
  drag = { x: e.clientX, y: e.clientY, ...position.value, pointer: e.pointerId }
  fab.value?.setPointerCapture(e.pointerId)
}
function move(e: PointerEvent) {
  if (!drag || drag.pointer !== e.pointerId) return
  const dx = e.clientX - drag.x, dy = e.clientY - drag.y
  if (Math.hypot(dx, dy) > 6) moved = true
  if (!moved) return
  position.value = { right: drag.right - dx, bottom: drag.bottom - dy }; clampPosition()
}
function up(e: PointerEvent) {
  if (!drag || drag.pointer !== e.pointerId) return
  drag = undefined
  if (fab.value?.hasPointerCapture(e.pointerId)) fab.value.releasePointerCapture(e.pointerId)
  try { localStorage.setItem('support-button-position', JSON.stringify(position.value)) } catch { /* Optional preference. */ }
}
async function toggle(e: MouseEvent) {
  if (moved && e.detail !== 0) { moved = false; return }
  opened.value = !opened.value
  if (opened.value) {
    refreshAvailability()
    await nextTick(); close.value?.focus()
    if (admin.value) void loadInbox()
    void refreshUnread()
  } else fab.value?.focus()
}
function dismiss() { opened.value = false; fab.value?.focus() }
async function loadInbox(more = false) {
  if (controller.signal.aborted || !auth.isAuthenticated || !admin.value) return
  if (inboxLoading.value) { if (!more) inboxAgain = true; return }
  inboxLoading.value = true; inboxError.value = ''
  try {
    // Refresh all loaded pages so a read/new message does not collapse the list
    // back to its first 50 customers. Track raw offsets separately from deduping.
    const target = Math.max(inboxOffset, 50)
    let offset = more ? inboxOffset : 0
    const merged = new Map(more ? conversations.value.map(c => [c.user_id, c] as const) : [])
    let hasMore = false
    do {
      const page = await supportAPI.inbox(offset, controller.signal)
      if (controller.signal.aborted) return
      page.items.forEach(c => merged.set(c.user_id, c))
      offset += page.items.length; hasMore = page.has_more && page.items.length > 0
    } while (!more && hasMore && offset < target)
    conversations.value = [...merged.values()].sort((a, b) => Date.parse(b.last_message_at) - Date.parse(a.last_message_at) || b.user_id - a.user_id)
    inboxOffset = offset; inboxMore.value = hasMore
  } catch (e) { if (!controller.signal.aborted) inboxError.value = supportError(e) }
  finally {
    inboxLoading.value = false
    if (inboxAgain && !controller.signal.aborted) { inboxAgain = false; void loadInbox() }
  }
}
async function refreshUnread() {
  if (controller.signal.aborted || !auth.isAuthenticated || document.visibilityState === 'hidden') return
  if (refreshing) { unreadAgain = true; return }
  refreshing = true
  try {
    const heartbeat = !admin.value && Date.now() >= nextHeartbeat
    const result = await supportAPI.unread(admin.value, controller.signal, heartbeat)
    if (controller.signal.aborted) return
    if (heartbeat) nextHeartbeat = Date.now() + SUPPORT_PRESENCE_INTERVAL_MS
    if (result.count > 0 && (result.latest_id > latestNotified || result.count > unread.value)) {
      latestNotified = Math.max(latestNotified, result.latest_id)
      if (!opened.value || admin.value) app.showInfo(t('support.newMessages', { count: result.count }), 5000)
    }
    unread.value = result.count
    // Other administrators can read/reply without creating new incoming IDs.
    if (opened.value && admin.value) void loadInbox()
  } catch { /* Retry without creating a toast every polling interval. */ }
  finally {
    refreshing = false
    if (unreadAgain && !controller.signal.aborted) { unreadAgain = false; void refreshUnread() }
  }
}
function schedule() { clearTimeout(timer); if (!controller.signal.aborted && document.visibilityState !== 'hidden' && auth.isAuthenticated) timer = setTimeout(async () => { await refreshUnread(); schedule() }, 15000) }
function foreground() { refreshAvailability(); clearTimeout(timer); if (document.visibilityState !== 'hidden') void refreshUnread().finally(schedule) }
function changed() { void refreshUnread(); if (admin.value) void loadInbox() }
onMounted(() => {
  try {
    const saved = JSON.parse(localStorage.getItem('support-button-position') || 'null')
    if (saved && Number.isFinite(saved.right) && Number.isFinite(saved.bottom)) position.value = saved
  } catch { /* Ignore damaged preferences. */ }
  clampPosition(); foreground()
  window.addEventListener('resize', clampPosition)
  document.addEventListener('visibilitychange', foreground)
})
onBeforeUnmount(() => { controller.abort(); clearTimeout(timer); clearTimeout(availabilityTimer); window.removeEventListener('resize', clampPosition); document.removeEventListener('visibilitychange', foreground) })
</script>
<template>
    <button ref="fab" type="button" class="support-fab" :style="{ right: `${position.right}px`, bottom: `${position.bottom}px` }" :aria-label="title" :title="t('support.drag')" :aria-expanded="opened" aria-controls="support-window" @pointerdown="down" @pointermove="move" @pointerup="up" @pointercancel="up" @click="toggle">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" aria-hidden="true"><path d="M4 13v-1a8 8 0 0 1 16 0v1M4 12H3v6h4v-6H4Zm16 0h1v6h-4v-6h3ZM20 18c0 3-4 3-7 3"/><path d="M10 21h3" stroke-width="3" stroke-linecap="round"/></svg>
      <span>{{ title }}</span><span v-if="unread" class="support-badge" aria-live="polite">{{ unread > 99 ? '99+' : unread }}</span>
    </button>
    <section v-show="opened" id="support-window" class="support-window" :class="{ 'support-admin': admin }" role="dialog" :aria-label="title" @keydown.esc="dismiss">
      <header class="support-header">
        <div class="support-header-info">
          <div class="support-heading">
            <h2>{{ title }}</h2>
            <span v-if="!admin" class="support-status" :class="withinWorkingHours ? 'support-online' : 'support-offline'" role="status">
              <span v-if="withinWorkingHours" class="support-online-dot" aria-hidden="true"></span>
              <span v-else aria-hidden="true">🌙</span>
              {{ t(withinWorkingHours ? 'support.online' : 'support.offline') }}
            </span>
          </div>
          <p>{{ t(admin ? 'support.adminSubtitle' : 'support.subtitle') }}</p>
          <p v-if="!admin" class="support-hours">
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/></svg>
            <span>{{ t('support.workingHours') }}</span>
          </p>
        </div>
        <button ref="close" type="button" :aria-label="t('support.close')" @click="dismiss">×</button>
      </header>
      <div v-if="!auth.isAuthenticated" class="support-login"><p>{{ t('support.loginHint') }}</p><RouterLink to="/login" @click="dismiss">{{ t('support.login') }}</RouterLink></div>
      <div v-else class="support-body">
        <aside v-if="admin" class="support-inbox" :class="{ 'mobile-hidden': selected }">
          <div class="support-inbox-title"><span>{{ t('support.conversations') }}</span><button type="button" :disabled="inboxLoading" @click="loadInbox()">{{ t('support.refresh') }}</button></div>
          <p v-if="inboxError" class="support-inbox-error" role="alert">{{ inboxError }}</p>
          <p v-if="!conversations.length" class="support-inbox-empty">{{ t(inboxLoading ? 'support.loading' : 'support.noConversations') }}</p>
          <button v-for="conversation in conversations" :key="conversation.user_id" type="button" class="support-conversation" :class="{ selected: selected?.user_id === conversation.user_id }" @click="selected = conversation">
            <strong>{{ conversation.email }}</strong><span>{{ conversation.preview || (conversation.has_image ? t('support.image') : '') }}</span><small>{{ new Date(conversation.last_message_at).toLocaleString() }}</small><b v-if="conversation.unread">{{ conversation.unread > 99 ? '99+' : conversation.unread }}</b>
          </button>
          <button v-if="inboxMore" type="button" class="support-more" :disabled="inboxLoading" @click="loadInbox(true)">{{ t('support.more') }}</button>
        </aside>
        <main class="support-main" :class="{ 'mobile-hidden': admin && !selected }">
          <div v-if="admin && selected" class="support-recipient">
            <button type="button" :aria-label="t('support.back')" @click="selected = undefined">←</button>
            <span :title="selected.email">{{ selected.email }}</span>
            <SupportPresence v-if="opened" :key="selected.user_id" :user="selected.user_id" />
          </div>
          <SupportThread v-if="!admin || selected" :key="`${admin}:${selected?.user_id || auth.user?.id}`" :admin="admin" :user="selected?.user_id || auth.user?.id || 0" :initial-draft="drafts.get(selected?.user_id || auth.user?.id || 0)" :active="opened" @draft="saveDraft" @changed="changed" />
          <p v-else class="support-pick">{{ t('support.pickConversation') }}</p>
        </main>
      </div>
    </section>
</template>
<style scoped>
.support-fab,.support-window { --support-accent:#b9dcf8; --support-accent-ink:#285777; --support-accent-hover:#a8d2f4; --support-accent-link:#32698f; --support-focus:#679bc2; }
.support-fab { position:fixed; z-index:105; display:flex; align-items:center; justify-content:center; gap:9px; width:136px; height:52px; border:1px solid #e5f0fa; border-radius:28px; color:var(--support-accent-ink); background:var(--support-accent); box-shadow:0 6px 24px #89bce530; font-size:13px; font-weight:600; touch-action:none; user-select:none; cursor:grab; }
.support-fab:hover { background:var(--support-accent-hover); }.support-fab:active { cursor:grabbing; }.support-fab svg { width:23px; height:23px; }.support-fab:focus-visible { outline:3px solid var(--support-focus); outline-offset:3px; }
.support-badge { position:absolute; top:-5px; right:0; border:2px solid white; min-width:23px; padding:2px 5px; border-radius:14px; background:#ef4444; color:white; font-size:11px; }
.support-window { --support-bg:#f4f9fe; --support-card:#ffffff; --support-line:#dfeaf4; --support-text:#293b4b; --support-muted:#63768a; position:fixed; z-index:106; right:20px; bottom:88px; width:400px; max-width:calc(100vw - 24px); height:600px; max-height:calc(100dvh - 112px); display:flex; flex-direction:column; border:1px solid var(--support-line); border-radius:20px; background:var(--support-card); color:var(--support-text); overflow:hidden; box-shadow:0 16px 70px #1d354d30; }
.support-admin { width:760px; }
:global(.dark .support-window) { --support-bg:#142130; --support-card:#1e2d40; --support-line:#384c63; --support-text:#e6eff8; --support-muted:#a8bbcf; --support-accent-link:#b9dcf8; }
.support-window button:focus-visible,.support-window a:focus-visible { outline:2px solid var(--support-focus); outline-offset:2px; }
.support-header { display:flex; align-items:center; justify-content:space-between; padding:17px 20px; border-bottom:1px solid var(--support-line); flex-shrink:0; }.support-header h2 { font-size:15px; font-weight:700; }.support-header p { color:var(--support-muted); font-size:11px; margin-top:3px; }.support-header button { font-size:28px; padding:0 4px; color:var(--support-muted); }
.support-header-info { min-width:0; }.support-heading { display:flex; align-items:center; flex-wrap:wrap; gap:9px; }
.support-status { display:inline-flex; align-items:center; gap:6px; max-width:100%; padding:3px 8px; border-radius:999px; font-size:11px; font-weight:600; line-height:1.2; }
.support-online { background:#ecfdf5; color:#047857; }.support-offline { background:var(--support-bg); color:var(--support-muted); }
.support-online-dot { width:6px; height:6px; flex-shrink:0; border-radius:50%; background:#10b981; animation:support-online-pulse 2.4s ease-out infinite; }
.support-header .support-hours { display:flex; align-items:center; gap:5px; margin-top:7px; color:var(--support-muted); }.support-hours svg { width:13px; height:13px; flex-shrink:0; }
:global(.dark .support-online) { background:#064e3b; color:#6ee7b7; }
@keyframes support-online-pulse { 0% { box-shadow:0 0 0 0 #10b98150; } 75%,100% { box-shadow:0 0 0 5px #10b98100; } }
@media(prefers-reduced-motion:reduce) { .support-online-dot { animation:none; } }
.support-body { display:flex; flex:1; min-height:0; }.support-main { display:flex; flex-direction:column; flex:1; min-width:0; }.support-inbox { width:250px; flex-shrink:0; overflow:auto; border-right:1px solid var(--support-line); }.support-inbox-title { display:flex; justify-content:space-between; padding:14px; font-size:12px; color:var(--support-muted); }.support-inbox-title button { color:var(--support-accent-link); }
.support-conversation { display:block; position:relative; text-align:left; width:100%; padding:14px 36px 14px 14px; border-bottom:1px solid var(--support-line); }.support-conversation.selected { background:var(--support-bg); box-shadow:inset 3px 0 var(--support-accent-link); }.support-conversation strong,.support-conversation span { display:block; overflow:hidden; text-overflow:ellipsis; white-space:nowrap; }.support-conversation strong { font-size:12px; font-weight:600; }.support-conversation span { color:var(--support-muted); font-size:12px; margin:5px 0; }.support-conversation small { font-size:10px; color:var(--support-muted); }.support-conversation b { position:absolute; top:14px; right:8px; border-radius:10px; color:white; background:#ef4444; font-size:10px; padding:1px 5px; }
.support-inbox-error { padding:12px; color:#dc2626; font-size:12px; }.support-inbox-empty,.support-pick { text-align:center; color:var(--support-muted); font-size:13px; padding:40px 18px; }.support-more { display:block; margin:16px auto; font-size:12px; color:var(--support-accent-link); }.support-recipient { display:flex; align-items:center; gap:10px; padding:8px 14px; border-bottom:1px solid var(--support-line); font-size:12px; }.support-recipient span { overflow:hidden; text-overflow:ellipsis; white-space:nowrap; }.support-recipient button { font-size:20px; }
.support-login { margin:auto; text-align:center; padding:30px; font-size:14px; color:var(--support-muted); }.support-login a { display:inline-block; margin-top:20px; padding:9px 24px; color:var(--support-accent-ink); border-radius:10px; background:var(--support-accent); font-weight:600; }.support-login a:hover { background:var(--support-accent-hover); }
@media(max-width:600px) { .support-window { right:12px; bottom:84px; max-height:calc(100dvh - 100px); }.support-admin { width:calc(100vw - 24px); }.support-inbox { width:100%; }.mobile-hidden { display:none; } }
</style>
