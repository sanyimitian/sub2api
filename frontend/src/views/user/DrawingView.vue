<template>
  <AppLayout>
    <div class="drawing-workspace" :class="{ 'show-tasks': viewMode === 'tasks' }">
      <aside class="conversation-panel" :class="{ 'mobile-open': showConversations }">
        <div class="conversation-heading"><span>{{ t('drawing.conversations') }}</span><button type="button" class="icon-button" :aria-label="t('drawing.newChat')" :disabled="creating" @click="newConversation"><Icon name="plus" /></button></div>
        <button type="button" class="new-conversation" :disabled="creating" @click="newConversation"><Icon name="plus" size="sm" />{{ t('drawing.newChat') }}</button>
        <div class="conversation-list">
          <div v-for="conversation in conversations" :key="conversation.id" class="conversation-row" :class="{ active: selectedId === conversation.id }">
            <button type="button" class="conversation-select" :aria-current="selectedId === conversation.id ? 'page' : undefined" @click="selectConversation(conversation.id)"><Icon name="chat" size="sm" /><span>{{ conversation.title === '新对话' ? t('drawing.untitled') : conversation.title }}</span></button>
            <button type="button" class="conversation-delete" :aria-label="t('drawing.deleteChat')" @click="deleteConversation(conversation.id)"><Icon name="trash" size="xs" /></button>
          </div>
          <button v-if="hasMoreConversations" type="button" class="text-button" :disabled="loadingConversations" @click="loadConversations(true)">{{ t('drawing.loadMore') }}</button>
        </div>
        <RouterLink to="/my-gallery" class="storage-footer">
          <div class="flex justify-between gap-2"><span>{{ t('drawing.storage') }}</span><Icon name="chevronRight" size="xs" /></div>
          <div class="storage-track"><span :style="{ width: storagePercent + '%' }"></span></div>
          <span v-if="storage" class="text-xs">{{ formatDrawingBytes(storage.used_bytes) }} / {{ formatDrawingBytes(storage.limit_bytes) }}</span>
        </RouterLink>
      </aside>

      <section class="chat-panel">
        <header class="chat-heading">
          <div class="flex items-center gap-2"><button type="button" class="icon-button mobile-conversations" :aria-label="t('drawing.conversations')" @click="showConversations = !showConversations"><Icon name="chat" /></button><span class="brand-mark"><Icon name="sparkles" size="sm" /></span><h1>{{ t('drawing.title') }}</h1></div>
          <div class="workspace-navigation"><div class="workspace-tabs"><button type="button" :class="{ active: viewMode === 'conversation' }" :aria-pressed="viewMode === 'conversation'" @click="viewMode = 'conversation'">{{ t('drawing.createWorkspace') }}</button><button type="button" :class="{ active: viewMode === 'tasks' }" :aria-pressed="viewMode === 'tasks'" @click="viewMode = 'tasks'">{{ t('drawing.tasks') }}</button></div><RouterLink to="/my-gallery" class="gallery-link">{{ t('drawing.gallery') }}<Icon name="chevronRight" size="xs" /></RouterLink></div>
        </header>

        <DrawingTaskPanel v-if="viewMode === 'tasks'" :reuse-disabled="loadingKeys || loadingModels || restoring" @open="openTask($event)" @reuse="openTask($event, true)" />
        <div v-show="viewMode === 'conversation'" ref="historyElement" class="chat-history" aria-live="polite" :aria-busy="loadingMessages">
          <div v-if="loadingMessages" class="empty-state muted">{{ t('drawing.loading') }}</div>
          <div v-else-if="!messages.length" class="empty-state">
            <div class="welcome-symbol"><Icon name="sparkles" size="xl" /></div>
            <h2>{{ t('drawing.welcome') }}</h2><p>{{ t('drawing.welcomeHint') }}</p>
            <div class="welcome-chips"><span>1K · 2K · 4K</span><span>{{ t('drawing.edit') }}</span><span>{{ t('drawing.generate') }}</span></div>
          </div>
          <div v-else class="message-column">
            <button v-if="hasOlder" type="button" class="text-button" :disabled="loadingOlder" @click="loadOlder">{{ t(loadingOlder ? 'drawing.loading' : 'drawing.older') }}</button>
            <article v-for="message in messages" :id="`drawing-message-${message.id}`" :key="message.id" class="message-turn">
              <div class="user-message"><p>{{ message.request.prompt }}</p><div v-if="message.assets.some(a => a.kind === 'reference')" class="reference-history"><button v-for="asset in message.assets.filter(a => a.kind === 'reference')" :key="asset.id" type="button" :aria-label="t('drawing.preview')" @click="preview = asset"><DrawingImage :asset="asset" /></button></div></div>
              <div class="assistant-message"><div class="message-model"><Icon name="sparkles" size="sm" /><span>{{ message.model }}</span><span class="muted">{{ message.request.options.resolution }} · {{ message.request.options.count }}</span></div>
                <div v-if="message.status === 'processing'" class="generation-progress"><span class="pulse-dot"></span>{{ t('drawing.generating') }}<div class="progress-shimmer"></div></div>
                <p v-if="message.error" role="status" class="error-message">{{ message.error }}</p>
                <div v-if="message.assets.some(a => a.kind === 'generated')" class="result-grid"><button v-for="asset in message.assets.filter(a => a.kind === 'generated')" :key="asset.id" type="button" class="result-image" :aria-label="t('drawing.preview')" @click="preview = asset"><DrawingImage :asset="asset" /></button></div>
                <p v-else-if="message.status === 'completed'" class="muted text-sm">{{ t('drawing.deletedFromGallery') }}</p>
                <div v-if="message.status !== 'processing'" class="result-actions"><RouterLink v-if="message.status === 'completed' && message.assets.some(a => a.kind === 'generated')" to="/my-gallery">{{ t('drawing.saved') }}</RouterLink><button type="button" class="text-button" :disabled="loadingKeys || loadingModels || restoring" @click="reuseMessage(message)"><Icon name="refresh" size="xs" />{{ t('drawing.retry') }}</button></div>
              </div>
            </article>
          </div>
        </div>

        <div class="composer-wrap">
          <div v-if="error" class="composer-notice" role="alert">{{ error }}<button type="button" :aria-label="t('drawing.close')" @click="error = ''"><Icon name="x" size="sm" /></button></div>
          <div v-if="storage && insufficientSpace && !pending" class="storage-warning" role="status">{{ t('drawing.full') }} <RouterLink to="/my-gallery">{{ t('drawing.cleanup') }} →</RouterLink></div>
          <div v-if="storage?.generation_blocked" class="storage-warning" role="status">{{ t(storage.generation_block_reason === 'disk_full' ? 'drawing.diskFull' : 'drawing.diskUnavailable') }}</div>
          <fieldset class="composer-fields" :disabled="restoring" :aria-busy="restoring">
          <h2 class="parameters-heading">{{ t('drawing.parameters') }}</h2>
          <div id="drawing-settings" class="settings-panel">
            <div><label for="drawing-model">{{ t('drawing.model') }}</label><Select id="drawing-model" v-model="options.model" :aria-label="t('drawing.model')" :options="modelOptions" searchable :disabled="restoring || loadingModels || !models.length" /></div>
            <div><label for="drawing-ratio">{{ t('drawing.ratio') }}</label><Select id="drawing-ratio" v-model="options.ratio" :aria-label="t('drawing.ratio')" :options="ratioOptions" searchable :disabled="restoring" /></div>
            <div><label for="drawing-resolution">{{ t('drawing.resolution') }}</label><Select id="drawing-resolution" v-model="options.resolution" :aria-label="t('drawing.resolution')" :options="resolutionOptions" :disabled="restoring" /></div>
            <div><label for="drawing-quality">{{ t('drawing.quality') }}</label><Select id="drawing-quality" v-model="options.quality" :aria-label="t('drawing.quality')" :options="qualityOptions" :disabled="restoring" /></div>
            <div><label for="drawing-count">{{ t('drawing.count') }}</label><Select id="drawing-count" v-model="options.count" :aria-label="t('drawing.count')" :options="[1, 2, 3, 4].map(value => ({ value, label: String(value) }))" :disabled="restoring" /></div>
            <div><label for="drawing-format">{{ t('drawing.outputFormat') }}</label><Select id="drawing-format" v-model="options.output_format" :aria-label="t('drawing.outputFormat')" :options="formatOptions" :disabled="restoring" /></div>
            <div><label for="drawing-background">{{ t('drawing.background') }}</label><Select id="drawing-background" v-model="options.background" :aria-label="t('drawing.background')" :options="backgroundOptions" :disabled="restoring" /></div>
            <div v-if="options.ratio === 'custom'" class="custom-ratio"><label>{{ t('drawing.custom') }}</label><div><input v-model.number="options.custom_width" type="number" min="1" max="20" :aria-label="t('drawing.width')" /><span>:</span><input v-model.number="options.custom_height" type="number" min="1" max="20" :aria-label="t('drawing.height')" /></div></div>
            <p v-if="invalidCustomRatio" class="size-hint" role="alert">{{ t('drawing.invalidCustomRatio') }}</p>
            <p class="size-hint">{{ t('drawing.dimensions') }} {{ outputDimensions }}</p>
            <p class="size-hint">{{ t('drawing.formatHint') }}</p>
          </div>
          <div class="composer" @paste="pasteImages">
            <div class="composer-toolbar"><div class="mode-tabs" role="tablist" :aria-label="t('drawing.title')"><button type="button" role="tab" :aria-selected="mode === 'edit'" :class="{ selected: mode === 'edit' }" @click="mode = 'edit'">{{ t('drawing.edit') }}</button><button type="button" role="tab" :aria-selected="mode === 'generate'" :class="{ selected: mode === 'generate' }" @click="mode = 'generate'">{{ t('drawing.generate') }}</button></div></div>
            <div class="key-row"><label for="drawing-key">{{ t('drawing.key') }}</label><select id="drawing-key" v-model="keyId" :disabled="loadingKeys"><option :value="0" disabled>{{ t('drawing.key') }}</option><option v-for="key in keys" :key="key.id" :value="key.id">{{ key.name }} · {{ key.group?.name }}</option></select><span class="model-summary">{{ loadingModels ? t('drawing.loading') : effectiveModel?.id || t('drawing.noModels') }}</span></div>
            <p v-if="!loadingKeys && !keys.length" class="empty-key">{{ t('drawing.noKeys') }} <RouterLink to="/keys">→</RouterLink></p>
            <p v-else-if="keyId && !loadingModels && !models.length" class="empty-key" role="status">{{ t('drawing.noModels') }}</p>
            <div v-if="mode === 'edit' && uploads.length" class="upload-strip"><ImageAttachment v-for="(upload, index) in uploads" :key="upload.url" :src="upload.url" :name="upload.file.name" :preview-label="t('drawing.preview')" :remove-label="t('drawing.remove')" :remove-disabled="restoring" @remove="removeUpload(index)" /></div>
            <form class="input-row" @submit.prevent="submit">
              <button v-if="mode === 'edit'" type="button" class="icon-button upload-button" :title="t('drawing.uploadHint')" :aria-label="t('drawing.upload')" @click="fileInput?.click()"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6"><rect x="3" y="3" width="18" height="18" rx="3"/><circle cx="8" cy="8" r="1.5"/><path d="m3 16 5-5 4 4 3-3 6 6"/></svg></button>
              <input ref="fileInput" type="file" multiple accept="image/png,image/jpeg,image/webp" class="hidden" @change="addUploads" />
              <textarea ref="promptInput" v-model="prompt" :placeholder="t(mode === 'edit' ? 'drawing.editPrompt' : 'drawing.prompt')" :aria-label="t(mode === 'edit' ? 'drawing.editPrompt' : 'drawing.prompt')" maxlength="8000" rows="2" @keydown="promptKeydown"></textarea>
              <button type="submit" class="send-button" :disabled="!canSend" :aria-label="t('drawing.send')"><span v-if="submitting || pending || restoring" class="h-5 w-5 animate-spin rounded-full border-2 border-white/30 border-t-white"></span><Icon v-else name="sparkles" size="sm" /><span>{{ t(restoring ? 'drawing.loading' : pending ? 'drawing.statusprocessing' : 'drawing.send') }}</span></button>
            </form>
            <div class="composer-caption"><span>{{ t('drawing.enterHint') }}</span><span :title="t('drawing.reserveHint')">{{ options.resolution }} · {{ options.ratio }} · {{ options.count }}</span></div>
          </div>
          </fieldset>
        </div>
      </section>
    </div>
    <DrawingPreview :asset="preview" @close="preview = null" />
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import Icon from '@/components/icons/Icon.vue'
import Select from '@/components/common/Select.vue'
import ImageAttachment from '@/components/common/ImageAttachment.vue'
import DrawingImage from '@/components/drawing/DrawingImage.vue'
import DrawingPreview from '@/components/drawing/DrawingPreview.vue'
import DrawingTaskPanel from '@/components/drawing/DrawingTaskPanel.vue'
import { keysAPI } from '@/api/keys'
import { drawingAPI, drawingDimensions, drawingError, formatDrawingBytes, supportsDrawingOptions, validDrawingCustomRatio, type DrawingAsset, type DrawingConversation, type DrawingMessage, type DrawingModel, type DrawingOptions, type DrawingRequest, type DrawingStorage, type DrawingTask } from '@/api/drawing'
import type { ApiKey } from '@/types'
import { readDrawingCache, writeDrawingCache } from '@/utils/drawingCache'
import { clipboardImages } from '@/utils/clipboardImages'
const { t } = useI18n()
const conversations = ref<DrawingConversation[]>(readDrawingCache('conversations:0') || [])
const selectedId = ref(readDrawingCache<string>('selectedConversation') || '')
const messages = ref<DrawingMessage[]>(readDrawingCache(`messages:${selectedId.value}:0`) || [])
const keys = ref<ApiKey[]>([])
const models = ref<DrawingModel[]>([])
const storage = ref<DrawingStorage | null>(null)
const keyId = ref(0)
const prompt = ref('')
const mode = ref<'generate' | 'edit'>('generate')
const defaultOptions: DrawingOptions = { model: 'auto', ratio: '1:1', resolution: '1K', quality: 'auto', count: 1, custom_width: 1, custom_height: 1, output_format: '', background: '' }
const options = reactive<DrawingOptions>({ ...defaultOptions })
const uploads = ref<Array<{ file: File; url: string }>>([])
const preview = ref<DrawingAsset | null>(null)
const error = ref('')
const loadingKeys = ref(true)
const loadingModels = ref(false)
const loadingMessages = ref(false)
const loadingOlder = ref(false)
const loadingConversations = ref(false)
const creating = ref(false)
const submitting = ref(false)
const viewMode = ref<'conversation' | 'tasks'>('conversation')
const restoring = ref(false)
const showConversations = ref(false)
const hasOlder = ref(false)
const hasMoreConversations = ref(false)
const historyElement = ref<HTMLElement>()
const promptInput = ref<HTMLTextAreaElement>()
const fileInput = ref<HTMLInputElement>()
let alive = true
let modelSequence = 0
let messageSequence = 0
let olderSequence = 0
let conversationSequence = 0
let conversationOffset = conversations.value.length
let refreshSequence = 0
let storageSequence = 0
let restorationSequence = 0
let pollTimer: ReturnType<typeof setTimeout> | undefined
let pollingStarted = false
let lastStorageCheck = 0
let retryRequest: { signature: string; id: string } | null = null
let modelsReady: Promise<void> = Promise.resolve()
const effectiveModel = computed(() => options.model === 'auto' ? models.value.find(model => supportsDrawingOptions(model, options)) : models.value.find(model => model.id === options.model))
const outputDimensions = computed(() => effectiveModel.value?.legacy_size && options.ratio !== 'auto' ? ({ '3:2': '1536 × 1024', '2:3': '1024 × 1536' }[options.ratio] || '1024 × 1024') : drawingDimensions(options))
const selectedModels = computed(() => options.model === 'auto' ? models.value : models.value.filter(model => model.id === options.model))
function optionAllowed(field: keyof DrawingOptions, value: string): boolean { return selectedModels.value.some(model => supportsDrawingOptions(model, { ...options, [field]: value })) }
const resolutionOptions = computed(() => ['1K', '2K', '4K'].map(value => ({ value, label: value, disabled: !optionAllowed('resolution', value) })))
const pending = computed(() => messages.value.some(message => message.status === 'processing') || (storage.value?.reserved_bytes || 0) > 0)
const storagePercent = computed(() => storage.value ? Math.min(100, (storage.value.used_bytes + storage.value.reserved_bytes) / storage.value.limit_bytes * 100) : 0)
const insufficientSpace = computed(() => !!storage.value && storage.value.used_bytes + storage.value.reserved_bytes + options.count * storage.value.per_image_reservation_bytes + (mode.value === 'edit' ? uploads.value.reduce((sum, u) => sum + u.file.size, 0) : 0) > storage.value.limit_bytes)
const invalidCustomRatio = computed(() => options.ratio === 'custom' && !validDrawingCustomRatio(options))
// An uncached history snapshot must settle before creating a task in that chat.
// Otherwise its older result can hide a fast-completing task after submission.
const canSend = computed(() => !!prompt.value.trim() && !!keyId.value && !!effectiveModel.value && supportsDrawingOptions(effectiveModel.value, options) && !invalidCustomRatio.value && !!storage.value && !storage.value.generation_blocked && !insufficientSpace.value && !submitting.value && !pending.value && !restoring.value && !loadingModels.value && !loadingMessages.value && (mode.value !== 'edit' || uploads.value.length > 0))
const modelOptions = computed(() => [{ value: 'auto', label: t('drawing.auto') }, ...models.value.map(model => ({ value: model.id, label: model.id }))])
const ratioOptions = computed(() => [
  { value: '1:1', label: t('drawing.square') }, { value: '3:2', label: t('drawing.landscape') }, { value: '2:3', label: t('drawing.portrait') },
  { value: '7:4', label: t('drawing.wide') }, { value: '4:7', label: t('drawing.tall') },
  { value: 'auto', label: 'Auto' }, { value: 'custom', label: t('drawing.custom') },
].map(option => ({ ...option, disabled: !optionAllowed('ratio', option.value) })))
const qualityOptions = computed(() => [
  ...(['high', 'medium', 'low'] as const).map(value => ({ value, label: t(`drawing.${value}`), disabled: !optionAllowed('quality', value) })), { value: 'auto', label: 'Auto' },
])
const formatOptions = computed(() => [{ value: '', label: t('drawing.modelDefault') }, ...['png', 'jpeg', 'webp'].map(value => ({ value, label: value.toUpperCase(), disabled: !optionAllowed('output_format', value) }))])
const backgroundOptions = computed(() => [{ value: '', label: t('drawing.modelDefault') }, ...['auto', 'opaque', 'transparent'].map(value => ({ value, label: t(`drawing.background_${value}`), disabled: !optionAllowed('background', value) }))])
watch(keyId, id => { modelsReady = loadModels(id) })
async function loadModels(id: number) {
  const sequence = ++modelSequence
  models.value = []; options.model = 'auto'
  if (!id) { loadingModels.value = false; return }
  loadingModels.value = true
  try {
    const result = await drawingAPI.models(id)
    if (alive && sequence === modelSequence) {
      models.value = result
      if (!result.some(model => supportsDrawingOptions(model, options)) && result[0]) normalizeOptions(result[0])
    }
  }
  catch (e) { if (sequence === modelSequence) error.value = drawingError(e) }
  finally { if (sequence === modelSequence) loadingModels.value = false }
}
function normalizeOptions(model: DrawingModel) {
  if (!model.quality) options.quality = 'auto'
  if (!model.ratios.includes(options.ratio)) options.ratio = '1:1'
  if (!model.resolutions.includes(options.resolution)) options.resolution = '1K'
  if (options.output_format && !model.output_formats?.includes(options.output_format)) options.output_format = ''
  if (options.background && !model.backgrounds?.includes(options.background)) options.background = ''
  if (options.background === 'transparent' && options.output_format === 'jpeg') options.output_format = 'png'
}
watch(() => options.model, id => {
  const model = models.value.find(item => item.id === id)
  if (model) normalizeOptions(model)
})
async function loadConversations(append = false) {
  if (append && loadingConversations.value) return
  const sequence = ++conversationSequence
  const offset = append ? conversationOffset : 0
  loadingConversations.value = true
  try {
    const items = await drawingAPI.conversations(offset)
    if (!alive || sequence !== conversationSequence) return
    const existing = new Set(conversations.value.map(conversation => conversation.id))
    conversations.value = append ? [...conversations.value, ...items.filter(item => !existing.has(item.id))] : items
    conversationOffset = offset + items.length
    hasMoreConversations.value = items.length === 100
  } catch (e) { if (alive && sequence === conversationSequence) error.value = drawingError(e) }
  finally { if (sequence === conversationSequence) loadingConversations.value = false }
}
function rememberConversation(conversation: DrawingConversation) {
  conversationSequence++; loadingConversations.value = false
  if (!conversations.value.some(item => item.id === conversation.id)) conversationOffset++
  conversations.value = [conversation, ...conversations.value.filter(item => item.id !== conversation.id)]
}
function forgetConversation(id: string) {
  conversationSequence++; loadingConversations.value = false
  if (conversations.value.some(item => item.id === id)) conversationOffset = Math.max(0, conversationOffset - 1)
  conversations.value = conversations.value.filter(item => item.id !== id)
  if (selectedId.value === id) {
    cancelRestoration(); messageSequence++; olderSequence++; loadingOlder.value = false; selectedId.value = ''; messages.value = []; hasOlder.value = false; loadingMessages.value = false
    writeDrawingCache('selectedConversation', '')
  }
}
async function selectConversation(id: string) {
  cancelRestoration()
  olderSequence++; loadingOlder.value = false
  viewMode.value = 'conversation'
  const cached = readDrawingCache<DrawingMessage[]>(`messages:${id}:0`)
  selectedId.value = id; messages.value = cached || []; hasOlder.value = cached?.length === 100; showConversations.value = false
  writeDrawingCache('selectedConversation', id)
  const sequence = ++messageSequence
  const refresh = ++refreshSequence
  const isCurrent = () => alive && selectedId.value === id && sequence === messageSequence
  loadingMessages.value = !cached
  if (cached) void scrollBottom()
  try {
    const result = await drawingAPI.messages(id)
    if (!isCurrent()) return false
    if (refresh === refreshSequence) { applyLatestMessages(result); await scrollBottom() }
    return isCurrent()
  }
  catch (e) {
    if (isCurrent() && refresh === refreshSequence) {
      error.value = drawingError(e)
      if ((e as { status?: number })?.status === 404) forgetConversation(id)
    }
    return false
  }
  finally { if (sequence === messageSequence) loadingMessages.value = false }
}
async function newConversation() {
  if (creating.value) return
  cancelRestoration()
  const sequence = messageSequence
  const draft = draftSignature()
  creating.value = true
  try {
    const conversation = await drawingAPI.createConversation()
    if (!alive) return
    rememberConversation(conversation)
    if (sequence !== messageSequence) return
    if (await selectConversation(conversation.id)) {
      if (draft === draftSignature()) prompt.value = ''
      promptInput.value?.focus()
    }
  }
  catch (e) { if (alive && sequence === messageSequence) error.value = drawingError(e) }
  finally { creating.value = false }
}
async function deleteConversation(id: string) {
  if (!window.confirm(t('drawing.deleteChatConfirm'))) return
  try { await drawingAPI.deleteConversation(id); if (!alive) return; const wasSelected = selectedId.value === id; forgetConversation(id); if (wasSelected && conversations.value[0]) await selectConversation(conversations.value[0].id) }
  catch (e) { error.value = drawingError(e) }
}
async function loadOlder() {
  const before = messages.value[0]?.seq
  if (loadingOlder.value || !hasOlder.value || !before) return false
  const id = selectedId.value
  const sequence = messageSequence
  const olderRequest = ++olderSequence
  loadingOlder.value = true
  const isCurrent = () => alive && id === selectedId.value && sequence === messageSequence && before === messages.value[0]?.seq
  try {
    const older = await drawingAPI.messages(id, before)
    // Polling may replace the entire visible window while this page is loading.
    if (!isCurrent()) return false
    const existing = new Set(messages.value.map(m => m.id))
    messages.value = [...older.filter(m => !existing.has(m.id)), ...messages.value]
    hasOlder.value = older.length === 100
    return older.length > 0 && (messages.value[0]?.seq || before) < before
  }
  catch (e) { if (isCurrent()) error.value = drawingError(e); return false }
  finally { if (olderRequest === olderSequence) loadingOlder.value = false }
}
function applyLatestMessages(updated: DrawingMessage[]) {
  const first = updated[0]?.seq || Infinity
  const updatedIDs = new Set(updated.map(message => message.id))
  const retained = messages.value.filter(message => message.seq < first)
  // Retain only contiguous history, without leaving stale processing rows behind.
  const keepOlder = updated.length === 100 && messages.value.some(message => updatedIDs.has(message.id)) && !retained.some(message => message.status === 'processing')
  messages.value = [...(keepOlder ? retained : []), ...updated]
  if (!keepOlder) hasOlder.value = updated.length === 100
}
async function refreshCurrent() {
  const id = selectedId.value
  const sequence = messageSequence
  const refreshMessages = !!id && !loadingMessages.value
  const refresh = refreshMessages ? ++refreshSequence : refreshSequence
  const isCurrent = () => alive && selectedId.value === id && sequence === messageSequence && refresh === refreshSequence
  const results = await Promise.allSettled([
    refreshStorage(),
    refreshMessages ? drawingAPI.messages(id).then(async updated => {
      if (!isCurrent()) return
      const atBottom = historyElement.value ? historyElement.value.scrollHeight - historyElement.value.scrollTop - historyElement.value.clientHeight < 120 : true
      applyLatestMessages(updated)
      if (atBottom) await scrollBottom()
    }).catch(e => {
      if (!isCurrent()) return
      if ((e as { status?: number })?.status === 404) forgetConversation(id)
      throw e
    }) : Promise.resolve(),
  ])
  for (const result of results) if (result.status === 'rejected') throw result.reason
}
async function refreshStorage() {
  const sequence = ++storageSequence
  const usage = await drawingAPI.storage()
  if (alive && sequence === storageSequence) { storage.value = usage; lastStorageCheck = Date.now() }
}
async function poll() {
  if (!alive) return
  if (document.visibilityState !== 'hidden') {
    try {
      if (pending.value) await refreshCurrent()
      else if (Date.now() - lastStorageCheck > 30000) await refreshStorage()
    } catch (e) { error.value = drawingError(e) }
  }
  if (alive) pollTimer = setTimeout(poll, 4000)
}
function startPolling() {
  if (!alive || pollingStarted) return
  pollingStarted = true
  clearTimeout(pollTimer)
  void poll()
}
function addUploads(event: Event) {
  if (restoring.value) return
  const input = event.target as HTMLInputElement
  const files = Array.from(input.files || []); input.value = ''
  addImageFiles(files)
}
function pasteImages(event: ClipboardEvent) {
  if (restoring.value) return
  const files = clipboardImages(event.clipboardData)
  if (!files.length) return
  event.preventDefault()
  addImageFiles(files)
}
function addImageFiles(files: File[]) {
  if (!files.length || restoring.value) return
  if (uploads.value.length + files.length > 4 || files.some(file => !['image/png', 'image/jpeg', 'image/webp'].includes(file.type) || file.size > 10 * 1048576)) { error.value = t('drawing.invalidUpload'); return }
  uploads.value.push(...files.map(file => ({ file, url: URL.createObjectURL(file) })))
  if (error.value === t('drawing.invalidUpload')) error.value = ''
  mode.value = 'edit'
}
function removeUpload(index: number) { if (restoring.value) return; URL.revokeObjectURL(uploads.value[index].url); uploads.value.splice(index, 1) }
function promptKeydown(event: KeyboardEvent) { if (event.key === 'Enter' && !event.shiftKey && !event.isComposing) { event.preventDefault(); void submit() } }
function cancelRestoration() { restorationSequence++; restoring.value = false }
function draftSignature() { return JSON.stringify([prompt.value, mode.value, keyId.value, options, uploads.value.map(upload => upload.url)]) }
async function reuseMessage(message: DrawingMessage) {
  if (restoring.value || loadingKeys.value || loadingModels.value) return
  // Explicit reuse starts a new attempt, unlike retransmitting a lost response.
  retryRequest = null
  restoring.value = true; error.value = ''; viewMode.value = 'conversation'
  const restoration = ++restorationSequence
  const conversation = selectedId.value
  const isCurrent = () => alive && restoration === restorationSequence && selectedId.value === conversation && keyId.value === message.request.api_key_id
  uploads.value.forEach(upload => URL.revokeObjectURL(upload.url)); uploads.value = []
  try {
    prompt.value = message.request.prompt; mode.value = message.request.mode
    Object.assign(options, defaultOptions, message.request.options)
    if (!keys.value.some(key => key.id === message.request.api_key_id)) {
      keyId.value = 0; error.value = t('drawing.taskKeyUnavailable'); return
    }
    keyId.value = message.request.api_key_id
    await nextTick(); await modelsReady
    if (!isCurrent()) return
    Object.assign(options, defaultOptions, message.request.options)
    const originalModel = models.value.find(model => model.id === message.model)
    options.model = originalModel?.id || 'auto'
    if (originalModel) normalizeOptions(originalModel)
    else {
      if (!effectiveModel.value && models.value[0]) normalizeOptions(models.value[0])
      error.value = t('drawing.taskModelChanged')
    }
    if (mode.value === 'edit') {
      const refs = message.assets.filter(asset => asset.kind === 'reference')
      if (!refs.length) error.value = t('drawing.noUpload')
      const restored = await Promise.all(refs.map(async asset => {
        const blob = await drawingAPI.image(asset.id)
        return new File([blob], `${asset.id}.${asset.content_type.split('/')[1]}`, { type: asset.content_type })
      }))
      if (!isCurrent()) return
      uploads.value.forEach(upload => URL.revokeObjectURL(upload.url))
      uploads.value = restored.map(file => ({ file, url: URL.createObjectURL(file) }))
    }
    if (isCurrent()) {
      restoring.value = false
      await nextTick(); if (isCurrent()) promptInput.value?.focus()
    }
  } catch (e) { if (isCurrent()) error.value = drawingError(e) }
  finally { if (restoration === restorationSequence) restoring.value = false }
}
async function openTask(task: DrawingTask, reuse = false) {
  const draft = draftSignature()
  const loaded = await selectConversation(task.request.conversation_id)
  if (!loaded) return
  if (reuse) { if (draft === draftSignature()) await reuseMessage(task); return }
  const sequence = messageSequence
  try {
    // Keep history contiguous when opening a task older than the latest page.
    while (!messages.value.some(message => message.id === task.id) && hasOlder.value) {
      const before = messages.value[0]?.seq
      if (!before || before <= task.seq) break
      const loadedOlder = await loadOlder()
      if (!alive || selectedId.value !== task.request.conversation_id || sequence !== messageSequence) return
      if (!loadedOlder) break
    }
    await nextTick(); document.getElementById(`drawing-message-${task.id}`)?.scrollIntoView({ block: 'center' })
  } catch (e) { error.value = drawingError(e) }
}
async function scrollBottom() { await nextTick(); if (historyElement.value) historyElement.value.scrollTop = historyElement.value.scrollHeight }
async function submit() {
  if (!canSend.value) return
  const draft = draftSignature()
  let sequence = messageSequence
  // Snapshot before the first await: edits made during admission belong to the next task.
  const references = mode.value === 'edit' ? [...uploads.value] : []
  const files = references.map(upload => upload.file)
  const payload = { conversation_id: selectedId.value, api_key_id: Number(keyId.value), mode: mode.value, prompt: prompt.value.trim(), options: { ...options } }
  // Hidden custom inputs can contain an unfinished draft; the server expects integers.
  if (payload.options.ratio !== 'custom') {
    payload.options.custom_width = 1
    payload.options.custom_height = 1
  }
  submitting.value = true; error.value = ''
  try {
    if (!payload.conversation_id) {
      const conversation = await drawingAPI.createConversation()
      if (!alive) return
      payload.conversation_id = conversation.id
      rememberConversation(conversation)
      if (sequence === messageSequence && !selectedId.value) {
        selectedId.value = conversation.id
        sequence = ++messageSequence
        writeDrawingCache('selectedConversation', conversation.id)
      }
    }
    // Local upload identities distinguish different bytes with identical file metadata.
    const signature = JSON.stringify([payload, references.map(upload => upload.url)])
    if (retryRequest?.signature !== signature) retryRequest = { signature, id: crypto.randomUUID() }
    const request: DrawingRequest = { ...payload, id: retryRequest.id }
    await drawingAPI.generate(request, files)
    retryRequest = null
    if (!alive) return
    if (selectedId.value === request.conversation_id && sequence === messageSequence && draft === draftSignature()) {
      prompt.value = ''; uploads.value.forEach(u => URL.revokeObjectURL(u.url)); uploads.value = []
    }
    await refreshCurrent(); await loadConversations(); await scrollBottom()
  } catch (e) { if (alive) { error.value = drawingError(e); if ((e as { status?: number })?.status === 404) forgetConversation(payload.conversation_id); try { await refreshCurrent() } catch { /* preserve original error */ } } }
  finally { submitting.value = false }
}
async function loadKeys() {
  try {
    const all: ApiKey[] = []
    for (let page = 1; ; page++) { const response = await keysAPI.list(page, 100, { status: 'active' }); all.push(...response.items); if (page >= response.pages || !response.items.length) break }
    if (!alive) return
    keys.value = all.filter(key => key.group?.allow_image_generation && ['openai', 'grok', 'gemini', 'composite'].includes(key.group.platform))
    keyId.value = keys.value[0]?.id || 0
  } catch (e) { error.value = drawingError(e) } finally { loadingKeys.value = false }
}
onMounted(async () => {
  // Slow or superseded startup requests must not prevent task-status updates.
  pollTimer = setTimeout(startPolling, 4000)
  // History starts immediately, independently of key/model and quota requests.
  const history = selectedId.value ? selectConversation(selectedId.value) : Promise.resolve()
  const results = await Promise.allSettled([loadKeys(), history, refreshStorage(), loadConversations().then(async () => {
    if (!alive) return
    if (!selectedId.value) {
      if (conversations.value[0]) await selectConversation(conversations.value[0].id)
      else { selectedId.value = ''; messages.value = []; loadingMessages.value = false }
    }
  })])
  for (const result of results) if (result.status === 'rejected') error.value = drawingError(result.reason)
  if (!alive) return
  startPolling()
})
onBeforeUnmount(() => { alive = false; clearTimeout(pollTimer); uploads.value.forEach(u => URL.revokeObjectURL(u.url)) })
</script>

<style scoped>
.drawing-workspace { --surface:#fff; --soft:#f7f8fb; --line:#e9ebf1; --ink:#273348; --muted:#939bab; display:flex; height:calc(100dvh - 144px); min-height:600px; color:var(--ink); background:var(--surface); border:1px solid var(--line); border-radius:22px; overflow:hidden; box-shadow:0 12px 40px #465b8a06; }
.dark .drawing-workspace { --surface:#141b2a; --soft:#1b2435; --line:#2a3446; --ink:#e1e7ef; --muted:#95a0b4; }
button,textarea,select,input { font:inherit; } button:disabled { opacity:.45; cursor:not-allowed; } button:focus-visible,a:focus-visible,textarea:focus-visible,input:focus-visible,select:focus-visible { outline:2px solid #879fff; outline-offset:3px; }
.conversation-panel { flex:0 0 20%; min-width:180px; display:flex; flex-direction:column; background:var(--soft); border-right:1px solid var(--line); padding:22px 12px 16px; }
.conversation-heading { display:flex; align-items:center; justify-content:space-between; padding:0 10px 18px; font-size:14px; font-weight:600; }
.icon-button { display:flex; align-items:center; justify-content:center; width:36px; height:36px; border-radius:10px; color:#65718a; flex-shrink:0; } .icon-button:hover { background:var(--soft); color:#657bf0; }
.new-conversation { display:flex; justify-content:center; align-items:center; gap:8px; padding:11px 8px; color:#5c71d9; border:1px solid #dce2f9; background:var(--surface); border-radius:12px; font-size:13px; margin-bottom:20px; }
.conversation-list { flex:1; overflow:auto; } .conversation-row { display:flex; border-radius:10px; margin-bottom:4px; } .conversation-row:hover,.conversation-row.active { background:var(--surface); } .conversation-row.active { box-shadow:0 2px 6px #1e365608; color:#6279d6; }
.conversation-select { display:flex; align-items:center; gap:9px; min-width:0; flex:1; padding:13px 9px; text-align:left; font-size:13px; } .conversation-select svg { flex-shrink:0; } .conversation-select span { overflow:hidden; white-space:nowrap; text-overflow:ellipsis; }
.conversation-delete { padding:6px; opacity:0; color:var(--muted); } .conversation-row:hover .conversation-delete,.conversation-delete:focus { opacity:1; }
.storage-footer { border-top:1px solid var(--line); padding:18px 8px 0; color:var(--muted); font-size:12px; } .storage-track { height:4px; border-radius:10px; background:var(--line); margin:11px 0 9px; overflow:hidden; } .storage-track span { display:block; height:100%; background:#93a6ee; }
.chat-panel { min-width:0; flex:1; display:flex; flex-direction:column; } .chat-heading { display:flex; align-items:center; justify-content:space-between; padding:19px 28px; border-bottom:1px solid var(--line); font-size:14px; } .chat-heading h1 { font-weight:600; } .brand-mark { display:flex; padding:7px; background:#eff1ff; color:#8a80d7; border-radius:9px; } .gallery-link { display:flex; align-items:center; gap:5px; color:var(--muted); font-size:12px; }
.chat-history { flex:1; overflow:auto; min-height:0; padding:24px 6%;  } .empty-state { display:flex; flex-direction:column; align-items:center; justify-content:center; height:100%; min-height:180px; text-align:center; } .welcome-symbol { padding:20px; border-radius:24px; background:linear-gradient(140deg,#f1efff,#edf5ff); color:#8a92dc; margin-bottom:23px; transform:rotate(-6deg); } .empty-state h2 { font-size:26px; letter-spacing:1px; font-weight:600; margin-bottom:12px; } .empty-state p { color:var(--muted); font-size:13px; } .welcome-chips { display:flex; gap:10px; margin-top:24px; } .welcome-chips span { border:1px solid var(--line); border-radius:20px; padding:5px 12px; font-size:11px; color:var(--muted); }
.message-column { max-width:1000px; margin:auto; } .message-turn { margin:10px 0 35px; } .user-message { max-width:85%; width:fit-content; margin-left:auto; padding:14px 18px; background:var(--soft); border-radius:17px 17px 5px 17px; font-size:14px; line-height:1.8; white-space:pre-wrap; overflow-wrap:anywhere; } .reference-history { display:flex; gap:8px; margin-top:10px; }.reference-history button { width:75px; }
.assistant-message { margin-top:22px; } .message-model { display:flex; flex-wrap:wrap; align-items:center; gap:9px; font-size:12px; margin-bottom:14px; } .message-model svg { color:#8d8ad6; } .muted { color:var(--muted); } .result-grid { display:grid; grid-template-columns:repeat(2,minmax(0,1fr)); gap:12px; max-width:700px; }.result-image { min-width:0; text-align:left; }.result-grid .result-image:only-child { grid-column:span 2; max-width:420px; width:100%; }
.result-actions { display:flex; gap:18px; font-size:11px; color:var(--muted); align-items:center; margin-top:12px; } .text-button { display:inline-flex; align-items:center; gap:5px; color:#8193ce; font-size:12px; padding:6px 0; }.generation-progress { position:relative; overflow:hidden; display:flex; gap:10px; align-items:center; padding:28px; background:var(--soft); border:1px solid var(--line); border-radius:16px; max-width:420px; color:var(--muted); font-size:13px; }.pulse-dot { width:7px; height:7px; background:#8b9fe7; border-radius:50%; animation:pulse 1.4s infinite; }.progress-shimmer { position:absolute; bottom:0; left:0; width:40%; height:2px; background:linear-gradient(90deg,transparent,#9bacef,transparent); animation:shimmer 2.3s infinite; } .error-message { color:#d77773; font-size:13px; padding:12px; background:#f59e0b08; border-radius:10px; }
.composer-wrap { padding:0 5% 18px; flex-shrink:0; }.composer { border-top:1px solid var(--line); padding-top:16px; }.composer-toolbar { display:flex; justify-content:space-between; align-items:center; margin-bottom:12px; }.mode-tabs { display:flex; padding:5px; border-radius:15px; background:var(--soft); }.mode-tabs button { padding:8px 17px; font-size:14px; color:#707a8f; border-radius:11px; }.mode-tabs button.selected { background:var(--surface); color:var(--ink); box-shadow:0 1px 4px #00000008; }.settings-active { background:#eef1ff; color:#8194e6; }.key-row { display:flex; align-items:center; gap:8px; margin-bottom:11px; font-size:11px; color:var(--muted); }.key-row select { max-width:48%; background:var(--soft); color:var(--ink); border:1px solid var(--line); border-radius:7px; padding:4px 7px; }.model-summary { margin-left:auto; white-space:nowrap; overflow:hidden; text-overflow:ellipsis; max-width:45%; }
.input-row { display:flex; align-items:center; gap:14px; }.input-row textarea { resize:vertical; min-height:60px; max-height:140px; flex:1; min-width:0; border:1px solid var(--line); border-radius:17px; padding:17px 20px; font-size:14px; background:var(--surface); color:var(--ink); line-height:24px; }.input-row textarea::placeholder { color:#a5adbd; }.upload-button svg,.send-button svg { width:24px; height:24px; }.send-button { width:50px; height:50px; border-radius:16px; background:#8ea9ff; color:#fff; display:flex; align-items:center; justify-content:center; flex-shrink:0; box-shadow:0 4px 10px #89a5ff30; }.send-button:hover:enabled { background:#7898fb; }.composer-caption { display:flex; justify-content:space-between; gap:8px; color:#a8afbf; font-size:10px; margin:10px 0 0; }
.settings-panel { border:1px solid var(--line); background:var(--soft); border-radius:20px; padding:20px; display:grid; grid-template-columns:repeat(3,minmax(0,1fr)); gap:14px; margin:0 0 15px; max-height:38vh; overflow:auto; }.settings-panel label { display:block; font-size:13px; margin-bottom:7px; color:#707c92; }.size-hint { grid-column:1/-1; color:var(--muted); font-size:12px; }.custom-ratio>div { display:flex; align-items:center; gap:7px; }.custom-ratio input { width:70px; min-width:0; border:1px solid var(--line); border-radius:9px; padding:8px; background:var(--surface); }.upload-strip { display:flex; flex-wrap:wrap; gap:16px; padding:8px 6px 12px 0; }.composer-notice,.storage-warning,.empty-key { font-size:12px; padding:10px 12px; border-radius:10px; margin-bottom:10px; background:#fff5ec; color:#a66b37; }.composer-notice { display:flex; justify-content:space-between; gap:10px; }.storage-warning a { text-decoration:underline; }.mobile-conversations { display:none; }
@keyframes pulse { 50% { opacity:.3; } } @keyframes shimmer { to { transform:translateX(260%); } }
@media(max-width:900px){ .drawing-workspace { height:calc(100dvh - 110px); min-height:550px; }.conversation-panel { min-width:155px; }.chat-heading { padding:15px 20px; }.chat-history { padding:20px; }.composer-wrap { padding:0 20px 15px; }.mode-tabs button { padding:8px 12px; }.settings-panel { gap:10px; padding:14px; }.model-summary { display:none; } }
@media(max-width:640px){ .drawing-workspace { position:relative; border-radius:16px; height:calc(100dvh - 106px); min-height:520px; }.conversation-panel { display:none; }.conversation-panel.mobile-open { display:flex; position:absolute; z-index:20; inset:59px auto 0 0; width:75%; box-shadow:12px 0 30px #0002; }.mobile-conversations { display:flex; }.chat-heading { padding:10px 12px; }.chat-history { padding:15px; }.composer-wrap { padding:0 12px 12px; }.settings-panel { grid-template-columns:repeat(2,minmax(0,1fr)); }.empty-state h2 { font-size:23px; }.input-row { gap:8px; }.input-row textarea { padding:12px; }.send-button { width:44px; height:44px; }.key-row select { max-width:75%; }.conversation-delete { opacity:1; }.welcome-chips { gap:5px; }.welcome-chips span { padding:5px 9px; } }
@media(prefers-reduced-motion:reduce){.pulse-dot,.progress-shimmer{animation:none}.chat-history{scroll-behavior:auto}}
.conversation-panel { flex:0 0 185px; min-width:0; }
.chat-panel { display:grid; grid-template-columns:minmax(280px,330px) minmax(0,1fr); grid-template-rows:auto minmax(0,1fr); }
.chat-heading { grid-column:1/-1; gap:12px; flex-wrap:wrap; padding:16px 20px; }
.workspace-navigation,.workspace-tabs { display:flex; align-items:center; gap:12px; }.workspace-tabs { gap:3px; padding:3px; border-radius:10px; background:var(--soft); }.workspace-tabs button { padding:7px 11px; border-radius:8px; font-size:12px; color:var(--muted); }.workspace-tabs button.active { color:#5b73b9; background:var(--surface); box-shadow:0 1px 5px #00000008; }
.dark .workspace-tabs button.active { color:#b4c6ff; }
.chat-history,.task-panel { grid-column:2; grid-row:2; }.chat-history { padding:24px; }
.composer-wrap { grid-column:1; grid-row:2; min-height:0; overflow:auto; border-right:1px solid var(--line); padding:20px 18px; background:var(--soft); }
.composer-fields { min-width:0; }
.parameters-heading { font-size:15px; font-weight:600; margin-bottom:18px; }.settings-panel { grid-template-columns:repeat(2,minmax(0,1fr)); gap:14px 10px; border:0; border-radius:0; padding:0; max-height:none; overflow:visible; background:transparent; }.settings-panel>div:first-child { grid-column:1/-1; }.settings-panel label { font-size:12px; }.size-hint { font-size:11px; line-height:1.6; }
.composer { padding-top:15px; }.mode-tabs { width:100%; border:1px solid var(--line); }.mode-tabs button { flex:1; font-size:12px; padding:8px; }.key-row { flex-wrap:wrap; }.key-row label { width:100%; }.key-row select { width:100%; max-width:100%; padding:8px; }.model-summary { display:none; }
.input-row { flex-wrap:wrap; gap:10px; }.input-row textarea { flex-basis:100%; width:100%; min-height:110px; max-height:240px; border-radius:11px; padding:12px; }.send-button { width:100%; height:43px; border-radius:10px; gap:8px; font-size:13px; background:#668aeb; }.send-button svg { width:18px; height:18px; }.composer-caption { flex-wrap:wrap; }
@media(max-width:1100px) { .drawing-workspace { position:relative; }.conversation-panel { display:none; }.conversation-panel.mobile-open { display:flex; position:absolute; z-index:20; inset:65px auto 0 0; width:240px; box-shadow:12px 0 30px #0002; }.mobile-conversations { display:flex; } }
@media(max-width:760px) { .drawing-workspace { height:auto; min-height:0; overflow:visible; }.chat-panel { display:flex; flex-direction:column; }.chat-heading { order:0; padding:12px; }.workspace-navigation { gap:8px; flex-wrap:wrap; }.workspace-tabs button { padding:7px 9px; }.composer-wrap { order:1; overflow:visible; border-right:0; border-bottom:1px solid var(--line); padding:18px 14px; }.chat-history,.task-panel { order:2; min-height:300px; overflow:visible; }.chat-history { padding:20px 14px; }.show-tasks .composer-wrap { display:none; }.conversation-panel.mobile-open { bottom:auto; max-height:65vh; width:80%; }.parameters-heading { margin-bottom:14px; }.settings-panel { gap:12px; }.settings-panel>div:first-child { grid-column:1/-1; } }
</style>
