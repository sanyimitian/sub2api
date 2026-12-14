<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { SUPPORT_PRESENCE_INTERVAL_MS, supportAPI } from '@/api/support'

const props = defineProps<{ user: number }>()
const { t } = useI18n()
const online = ref<boolean | null>()
let timer: ReturnType<typeof setTimeout> | undefined
let request: AbortController | undefined
let nextCheck = 0

async function refresh() {
  if (document.visibilityState === 'hidden') return
  const controller = new AbortController()
  request = controller
  try {
    const result = await supportAPI.presence(props.user, controller.signal)
    if (!controller.signal.aborted) online.value = result.online
  } catch {
    if (!controller.signal.aborted) online.value = null
  } finally {
    if (!controller.signal.aborted) {
      nextCheck = Date.now() + SUPPORT_PRESENCE_INTERVAL_MS
      timer = setTimeout(refresh, SUPPORT_PRESENCE_INTERVAL_MS)
    }
  }
}

function pause() {
  clearTimeout(timer)
  request?.abort()
}

function syncVisibility() {
  pause()
  if (document.visibilityState === 'hidden') return
  const remaining = nextCheck - Date.now()
  if (remaining > 0) timer = setTimeout(refresh, remaining)
  else void refresh()
}

onMounted(() => {
  document.addEventListener('visibilitychange', syncVisibility)
  syncVisibility()
})
onBeforeUnmount(() => {
  document.removeEventListener('visibilitychange', syncVisibility)
  pause()
})
</script>

<template>
  <span
    v-if="online !== undefined"
    class="support-presence"
    role="status"
    :class="{ 'is-online': online, 'is-unknown': online == null }"
    :title="online == null ? undefined : t('support.presenceHint')"
  >{{ t(online == null ? 'support.presenceUnknown' : online ? 'support.online' : 'support.customerOffline') }}</span>
</template>

<style scoped>
.support-presence {
  display: inline-flex;
  flex-shrink: 0;
  align-items: center;
  gap: 5px;
  color: var(--support-muted);
  font-size: 11px;
  font-weight: 500;
  white-space: nowrap;
}
.support-presence::before {
  content: '';
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: currentColor;
}
.is-online { color: #047857; }
.is-online::before { background: #10b981; }
.is-unknown::before { background: transparent; border: 1px solid currentColor; }
:global(.dark .support-presence.is-online) { color: #6ee7b7; }
</style>
