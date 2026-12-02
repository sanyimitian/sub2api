<template>
  <section class="task-panel" :aria-label="t('drawing.tasks')">
    <div class="task-toolbar">
      <div>
        <h2>{{ t('drawing.tasks') }}</h2>
        <p>{{ t('drawing.tasksHint') }}</p>
      </div>
      <div class="task-controls">
        <label class="status-filter">{{ t('drawing.taskStatus') }}
          <select v-model="status" @change="reload(true)">
            <option v-for="value in statuses" :key="value" :value="value">{{ t(value ? `drawing.status${value}` : 'drawing.allTasks') }}</option>
          </select>
        </label>
        <label class="auto-refresh"><input v-model="autoRefresh" type="checkbox" />{{ t('drawing.autoRefresh') }}</label>
        <button type="button" class="task-button" :disabled="loading" @click="reload()"><Icon name="refresh" size="sm" />{{ t('drawing.refresh') }}</button>
      </div>
    </div>
    <p v-if="error" class="task-error" role="alert">{{ error }}</p>
    <div class="task-list" :aria-busy="loading" aria-live="polite">
      <p v-if="!tasks.length" class="task-empty">{{ t(loading ? 'drawing.loading' : 'drawing.emptyTasks') }}</p>
      <article v-for="task in tasks" :key="task.id" class="task-card" :data-task-id="task.id">
        <div class="task-heading"><span class="task-status" :class="task.status">{{ t(`drawing.status${task.status}`) }}</span><time :datetime="task.created_at">{{ formatTime(task.created_at) }}</time></div>
        <p class="task-prompt">{{ task.request.prompt }}</p>
        <div class="task-details"><span>{{ task.model }}</span><span>{{ t(task.request.mode === 'edit' ? 'drawing.edit' : 'drawing.generate') }}</span><span>{{ task.request.options.resolution }} · {{ task.request.options.ratio }} · {{ t('drawing.taskImageCount', { count: task.request.options.count }) }}</span><span v-if="task.request.options.output_format">{{ task.request.options.output_format.toUpperCase() }}</span><span v-if="task.request.options.background">{{ t(`drawing.background_${task.request.options.background}`) }}</span></div>
        <p v-if="task.error" class="task-error" role="status">{{ task.error }}</p>
        <div v-if="generated(task).length" class="task-images">
          <button v-for="asset in generated(task)" :key="asset.id" type="button" :aria-label="t('drawing.preview')" @click="preview = asset"><DrawingImage :asset="asset" /></button>
        </div>
        <p v-else-if="task.status === 'completed'" class="task-note">{{ t('drawing.deletedFromGallery') }}</p>
        <div class="task-actions">
          <button type="button" class="task-button" @click="emit('open', task)">{{ t('drawing.openConversation') }}</button>
          <button v-if="task.status !== 'processing'" type="button" class="task-button primary" :disabled="reuseDisabled" @click="emit('reuse', task)">{{ t('drawing.reuseParameters') }}</button>
          <span class="task-conversation">{{ task.conversation_title === '新对话' ? t('drawing.untitled') : task.conversation_title }}</span>
        </div>
      </article>
      <button v-if="nextBefore" type="button" class="task-button load-more" :disabled="loading" @click="loadMore">{{ t(loading ? 'drawing.loading' : 'drawing.loadMore') }}</button>
    </div>
    <DrawingPreview :asset="preview" @close="preview = null" />
  </section>
</template>

<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import DrawingImage from './DrawingImage.vue'
import DrawingPreview from './DrawingPreview.vue'
import { drawingAPI, drawingError, type DrawingAsset, type DrawingTask, type DrawingTaskStatus } from '@/api/drawing'

defineProps<{ reuseDisabled?: boolean }>()
const emit = defineEmits<{ open: [task: DrawingTask]; reuse: [task: DrawingTask] }>()
const { t, locale } = useI18n()
const statuses: DrawingTaskStatus[] = ['', 'processing', 'completed', 'failed']
const status = ref<DrawingTaskStatus>('')
const tasks = ref<DrawingTask[]>([])
const nextBefore = ref(0)
const autoRefresh = ref(true)
const loading = ref(false)
const error = ref('')
const preview = ref<DrawingAsset | null>(null)
let pages = 1
let sequence = 0
let alive = true
let timer: ReturnType<typeof setTimeout> | undefined
const generated = (task: DrawingTask) => task.assets.filter(asset => asset.kind === 'generated')
function formatTime(value: string) { return new Date(value).toLocaleString(locale?.value || 'zh-CN') }

async function reload(reset = false) {
  if (reset) { pages = 1; tasks.value = []; nextBefore.value = 0 }
  const current = ++sequence
  const filter = status.value
  const depth = pages
  loading.value = true; error.value = ''
  try {
    const items: DrawingTask[] = []
    let cursor = 0
    let loaded = 0
    // Refresh every loaded page so status transitions cannot leave stale rows.
    do {
      const page = await drawingAPI.tasks(filter, cursor)
      if (!alive || current !== sequence) return
      items.push(...page.items); cursor = page.next_before; loaded++
    } while (cursor && loaded < depth)
    tasks.value = items; nextBefore.value = cursor; pages = loaded
  } catch (e) { if (alive && current === sequence) error.value = drawingError(e) }
  finally { if (alive && current === sequence) loading.value = false }
}
async function loadMore() {
  if (loading.value || !nextBefore.value) return
  const current = ++sequence
  loading.value = true; error.value = ''
  try {
    const page = await drawingAPI.tasks(status.value, nextBefore.value)
    if (!alive || current !== sequence) return
    const existing = new Set(tasks.value.map(task => task.id))
    tasks.value.push(...page.items.filter(task => !existing.has(task.id)))
    nextBefore.value = page.next_before; pages++
  } catch (e) { if (alive && current === sequence) error.value = drawingError(e) }
  finally { if (alive && current === sequence) loading.value = false }
}
async function poll() {
  if (autoRefresh.value && !loading.value && document.visibilityState !== 'hidden') await reload()
  if (alive) timer = setTimeout(poll, 5000)
}
onMounted(async () => { await reload(); if (alive) timer = setTimeout(poll, 5000) })
onBeforeUnmount(() => { alive = false; sequence++; clearTimeout(timer) })
</script>

<style scoped>
.task-panel { padding:24px; min-width:0; min-height:0; overflow:auto; }
.task-toolbar { display:flex; flex-wrap:wrap; gap:18px; justify-content:space-between; margin-bottom:22px; }
.task-toolbar h2 { font-size:18px; font-weight:600; }.task-toolbar p,.task-note { font-size:12px; color:var(--muted); margin-top:6px; }
.task-controls { display:flex; flex-wrap:wrap; align-items:center; gap:12px; font-size:12px; }.status-filter,.auto-refresh { display:flex; align-items:center; gap:7px; }
select { border:1px solid var(--line); background:var(--surface); border-radius:9px; padding:8px; color:var(--ink); }input { accent-color:#5a7deb; }
.task-list { display:flex; flex-direction:column; gap:14px; }.task-card { padding:18px; border:1px solid var(--line); border-radius:14px; background:var(--surface); }
.task-heading,.task-actions { display:flex; align-items:center; flex-wrap:wrap; gap:10px; }.task-heading time { margin-left:auto; font-size:11px; color:var(--muted); }
.task-status { font-size:11px; padding:4px 9px; border-radius:20px; }.processing { color:#4464be; background:#6485ff18; }.completed { color:#27906a; background:#2bab8018; }.failed { color:#d06a58; background:#e16a5018; }
.dark .processing { color:#9bb5ff; }.dark .completed { color:#71d6b0; }.dark .failed { color:#ffab98; }.dark .task-button.primary { color:#a7bdff; }
.task-prompt { margin:13px 0 10px; white-space:pre-wrap; overflow-wrap:anywhere; max-height:100px; overflow:auto; font-size:14px; line-height:1.6; }
.task-details { display:flex; flex-wrap:wrap; gap:7px 14px; font-size:11px; color:var(--muted); overflow-wrap:anywhere; }.task-details span { min-width:0; }
.task-images { display:grid; grid-template-columns:repeat(4,minmax(0,140px)); gap:9px; margin:15px 0; }.task-images button { min-width:0; }
.task-actions { margin-top:14px; }.task-conversation { margin-left:auto; font-size:11px; color:var(--muted); max-width:220px; overflow:hidden; text-overflow:ellipsis; white-space:nowrap; }
.task-button { display:inline-flex; align-items:center; justify-content:center; gap:6px; padding:7px 11px; border:1px solid var(--line); border-radius:8px; font-size:12px; background:var(--surface); }.task-button.primary { color:#5b78c7; background:#6c8af910; }.task-button:hover { border-color:#95aaec; }.task-button:disabled { opacity:.5; cursor:not-allowed; }
.task-error { color:#c16d59; background:#e58a6510; border-radius:8px; padding:10px; margin:12px 0; font-size:12px; overflow-wrap:anywhere; }.task-empty { padding:65px 12px; text-align:center; font-size:13px; color:var(--muted); }.load-more { align-self:center; }
button:focus-visible,select:focus-visible,input:focus-visible { outline:2px solid #8da6ee; outline-offset:3px; }
@media(max-width:700px) { .task-panel { padding:16px; }.task-card { padding:13px; }.task-controls { gap:9px; }.task-conversation { width:100%; max-width:100%; margin-left:0; }.task-images { grid-template-columns:repeat(2,minmax(0,1fr)); } }
</style>
