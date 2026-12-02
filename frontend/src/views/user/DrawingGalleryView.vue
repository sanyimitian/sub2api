<template>
  <AppLayout>
    <div class="gallery-page">
      <header class="gallery-header"><div><span class="gallery-eyebrow">YOUR CREATIVE SPACE</span><h1>{{ t('drawing.gallery') }}</h1></div><RouterLink to="/ai-drawing" class="create-link"><Icon name="plus" size="sm" />{{ t('drawing.start') }}</RouterLink></header>
      <div v-if="storage" class="gallery-storage"><div><div class="storage-title"><span>{{ t('drawing.storage') }}</span><strong>{{ formatDrawingBytes(storage.used_bytes) }} <span>/ {{ formatDrawingBytes(storage.limit_bytes) }}</span></strong></div><div class="storage-bar"><span :style="{ width: Math.min(100, (storage.used_bytes + storage.reserved_bytes) / storage.limit_bytes * 100) + '%' }"></span></div><p v-if="storage.reserved_bytes">{{ t('drawing.reserved') }} {{ formatDrawingBytes(storage.reserved_bytes) }}</p><p v-else>{{ t('drawing.quotaHint') }}</p></div><Icon name="sparkles" size="xl" class="storage-symbol" /></div>
      <div class="gallery-toolbar"><div class="gallery-tabs"><button v-for="filter in filters" :key="filter.value" type="button" :class="{ active: kind === filter.value }" @click="setKind(filter.value)">{{ filter.label }}</button></div><div class="gallery-tools"><label v-if="assets.length"><input type="checkbox" :checked="allSelected" :disabled="deleting" @change="toggleAll" />{{ t('drawing.selectAll') }}</label><span v-if="selected.size">{{ t('drawing.selected', { count: selected.size }) }}</span><button v-if="selected.size" type="button" class="delete-selected" :disabled="deleting" @click="deleteSelected"><Icon name="trash" size="sm" />{{ t('drawing.deleteSelected') }}</button><button type="button" :aria-label="t('drawing.refresh')" :disabled="loading" @click="load(false)"><Icon name="refresh" size="sm" :class="{ 'animate-spin': loading }" /></button></div></div>
      <p v-if="error" role="alert" class="gallery-error">{{ error }}</p>
      <div v-if="loading && !assets.length" class="gallery-empty"><span class="h-8 w-8 animate-spin rounded-full border-2 border-indigo-100 border-t-indigo-400"></span></div>
      <div v-else-if="!assets.length" class="gallery-empty"><div class="empty-art"><Icon name="sparkles" size="xl" /></div><h2>{{ t('drawing.emptyGallery') }}</h2><p>{{ t('drawing.emptyGalleryHint') }}</p><RouterLink to="/ai-drawing" class="create-link">{{ t('drawing.start') }} →</RouterLink></div>
      <div v-else class="gallery-grid"><article v-for="asset in assets" :key="asset.id" class="gallery-card" :class="{ selected: selected.has(asset.id) }"><div class="image-wrapper"><button type="button" class="image-button" :aria-label="t('drawing.preview')" @click="preview = asset"><DrawingImage :asset="asset" /></button><label class="image-check"><input type="checkbox" :checked="selected.has(asset.id)" :aria-label="asset.prompt || t('drawing.preview')" :disabled="deleting" @change="toggle(asset.id)" /></label><span class="image-kind">{{ t(asset.kind === 'generated' ? 'drawing.generated' : 'drawing.references') }}</span></div><div class="image-details"><p :title="asset.prompt">{{ asset.prompt }}</p><div><span>{{ asset.width }} × {{ asset.height }}</span><span>{{ formatDrawingBytes(asset.byte_size) }}</span></div><small>{{ asset.model }}</small></div></article></div>
      <button v-if="hasMore" type="button" class="load-more" :disabled="loading" @click="load(true)">{{ t(loading ? 'drawing.loading' : 'drawing.loadMore') }}</button>
    </div>
    <DrawingPreview :asset="preview" @close="preview = null" />
  </AppLayout>
</template>
<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import Icon from '@/components/icons/Icon.vue'
import DrawingImage from '@/components/drawing/DrawingImage.vue'
import DrawingPreview from '@/components/drawing/DrawingPreview.vue'
import { drawingAPI, drawingError, formatDrawingBytes, type DrawingAsset, type DrawingStorage } from '@/api/drawing'
import { useAppStore } from '@/stores/app'
import { readDrawingCache } from '@/utils/drawingCache'
const { t } = useI18n()
const app = useAppStore()
const assets = ref<DrawingAsset[]>(readDrawingCache('gallery::0') || [])
const selected = ref(new Set<string>())
const storage = ref<DrawingStorage | null>(null)
const preview = ref<DrawingAsset | null>(null)
const kind = ref('')
const error = ref('')
const loading = ref(false)
const deleting = ref(false)
const hasMore = ref(false)
let sequence = 0
let galleryOffset = assets.value.length
let alive = true
const filters = computed(() => [{ value: '', label: t('drawing.all') }, { value: 'generated', label: t('drawing.generated') }, { value: 'reference', label: t('drawing.references') }])
const allSelected = computed(() => !!assets.value.length && assets.value.every(asset => selected.value.has(asset.id)))
function toggle(id: string) { const next = new Set(selected.value); if (next.has(id)) next.delete(id); else next.add(id); selected.value = next }
function toggleAll() { selected.value = allSelected.value ? new Set() : new Set(assets.value.map(asset => asset.id)) }
function setKind(value: string) {
  kind.value = value; assets.value = readDrawingCache(`gallery:${value}:0`) || []
  galleryOffset = assets.value.length; hasMore.value = assets.value.length === 60
  selected.value = new Set(); void load(false)
}
async function load(append: boolean) {
  if (append && loading.value) return
  const current = ++sequence
  const offset = append ? galleryOffset : 0
  loading.value = true; error.value = ''
  try {
    const results = await Promise.allSettled([
      drawingAPI.gallery(offset, kind.value).then(items => {
        if (current !== sequence) return
        const unique = new Map((append ? assets.value : []).map(asset => [asset.id, asset]))
        items.forEach(asset => unique.set(asset.id, asset))
        assets.value = [...unique.values()]; hasMore.value = items.length === 60
        galleryOffset = offset + items.length
        if (!append) selected.value = new Set()
      }),
      drawingAPI.storage().then(usage => { if (current === sequence) storage.value = usage }),
    ])
    for (const result of results) if (result.status === 'rejected') throw result.reason
  } catch (e) { if (current === sequence) error.value = drawingError(e) }
  finally { if (current === sequence) loading.value = false }
}
async function deleteSelected() {
  if (deleting.value || !selected.value.size || !window.confirm(t('drawing.deleteConfirm', { count: selected.value.size }))) return
  deleting.value = true
  try {
    const ids = [...selected.value]
    for (let offset = 0; offset < ids.length; offset += 100) {
      const batch = ids.slice(offset, offset + 100)
      await drawingAPI.deleteAssets(batch)
      if (!alive) return
      // Commit each successful batch to the UI even if a later batch fails.
      sequence++; loading.value = false
      const removed = new Set(batch)
      galleryOffset = Math.max(0, galleryOffset - assets.value.filter(asset => removed.has(asset.id)).length)
      assets.value = assets.value.filter(asset => !removed.has(asset.id))
      selected.value = new Set([...selected.value].filter(id => !removed.has(id)))
      if (preview.value && removed.has(preview.value.id)) preview.value = null
    }
    app.showSuccess(t('drawing.deleted')); await load(false)
  } catch (e) { if (alive) { error.value = drawingError(e); try { const usage = await drawingAPI.storage(); if (alive) storage.value = usage } catch { /* retain deletion error */ } } }
  finally { deleting.value = false }
}
onMounted(() => load(false))
onBeforeUnmount(() => { alive = false; sequence++ })
</script>
<style scoped>
.gallery-page { max-width:1500px; margin:auto; color:#29374c; } .dark .gallery-page { color:#e4eaf4; }
.gallery-header { display:flex; align-items:center; justify-content:space-between; gap:20px; margin:8px 0 28px; }.gallery-eyebrow { font-size:10px; letter-spacing:2.5px; color:#99a1b2; }.gallery-header h1 { font-size:28px; font-weight:600; margin-top:8px; letter-spacing:1px; }.create-link { display:inline-flex; gap:7px; align-items:center; background:#8fa7ef; color:white; padding:11px 18px; border-radius:12px; font-size:13px; box-shadow:0 4px 12px #8fa7ef20; }
.gallery-storage { border:1px solid #e7eaf4; background:linear-gradient(105deg,#f8f9ff,#f7faff); border-radius:18px; padding:24px 28px; display:flex; align-items:center; justify-content:space-between; margin-bottom:30px; }.gallery-storage>div { width:min(650px,90%); }.storage-title { display:flex; align-items:center; gap:20px; justify-content:space-between; font-size:13px; }.storage-title strong { font-weight:500; }.storage-title strong span { color:#939daf; }.storage-bar { height:5px; border-radius:10px; background:#e7ebf6; margin:13px 0 10px; overflow:hidden; }.storage-bar span { display:block; height:100%; border-radius:10px; background:linear-gradient(90deg,#a4a9ec,#92b4f3); }.gallery-storage p { font-size:11px; color:#929cb0; }.storage-symbol { color:#a4b2e5; margin-right:20px; }
.gallery-toolbar { display:flex; align-items:center; justify-content:space-between; gap:16px; flex-wrap:wrap; margin-bottom:22px; }.gallery-tabs { display:flex; gap:4px; padding:4px; background:#eceff580; border-radius:11px; }.gallery-tabs button { padding:7px 15px; font-size:12px; border-radius:8px; color:#8390a6; }.gallery-tabs button.active { background:white; color:#5668a5; box-shadow:0 2px 6px #60708008; }.gallery-tools { display:flex; align-items:center; gap:15px; font-size:12px; color:#8c96a8; }.gallery-tools label { display:flex; gap:6px; align-items:center; }.gallery-tools input,.image-check input { accent-color:#8ba1e9; }.delete-selected { display:flex; align-items:center; gap:5px; color:#d17e7a; }
.gallery-grid { display:grid; grid-template-columns:repeat(4,minmax(0,1fr)); gap:22px; }.gallery-card { border:1px solid #e8ebf0; border-radius:17px; overflow:hidden; background:white; transition:box-shadow .2s,transform .2s; }.gallery-card:hover { box-shadow:0 12px 30px #3449780b; transform:translateY(-2px); }.gallery-card.selected { border-color:#9fb2ef; box-shadow:0 0 0 2px #9fb2ef30; }.image-wrapper { position:relative; padding:7px; }.image-button { display:block; width:100%; text-align:left; }.image-check { position:absolute; top:17px; left:17px; display:flex; background:#ffffffd9; border-radius:5px; padding:3px; }.image-check input { width:15px; height:15px; }.image-kind { position:absolute; bottom:17px; right:17px; padding:4px 7px; font-size:10px; background:#ffffffda; color:#657489; border-radius:7px; backdrop-filter:blur(5px); }.image-details { padding:6px 15px 15px; }.image-details p { font-size:13px; overflow:hidden; text-overflow:ellipsis; white-space:nowrap; margin-bottom:10px; }.image-details>div { display:flex; justify-content:space-between; font-size:11px; color:#9aa4b6; }.image-details small { display:block; overflow:hidden; text-overflow:ellipsis; white-space:nowrap; font-size:10px; color:#b0b8c5; margin-top:7px; }.gallery-empty { display:flex; flex-direction:column; justify-content:center; align-items:center; text-align:center; min-height:400px; }.empty-art { color:#9da7db; background:#eff1fc; padding:24px; border-radius:26px; margin-bottom:24px; }.gallery-empty h2 { font-size:21px; margin-bottom:12px; }.gallery-empty p { color:#98a2b4; font-size:13px; margin-bottom:25px; }.load-more { display:block; margin:30px auto; color:#869bd5; font-size:13px; }.gallery-error { padding:15px; border-radius:12px; background:#fff2ed; color:#bc785b; font-size:13px; margin-bottom:20px; }
.dark .gallery-storage { background:linear-gradient(105deg,#1b2338,#192738); border-color:#29364c; }.dark .gallery-card { background:#1b2435; border-color:#2e3b51; }.dark .gallery-tabs button.active { background:#28354c; color:#b5c1e7; }.dark .storage-bar { background:#303d55; }
button:disabled { opacity:.5; cursor:not-allowed; }button:focus-visible,a:focus-visible,input:focus-visible { outline:2px solid #8da6ee; outline-offset:3px; }
@media(min-width:1700px){.gallery-grid{grid-template-columns:repeat(5,minmax(0,1fr))}}
@media(max-width:1150px){.gallery-grid{grid-template-columns:repeat(3,minmax(0,1fr));gap:15px}}
@media(max-width:700px){.gallery-grid{grid-template-columns:repeat(2,minmax(0,1fr));gap:12px}.gallery-header h1{font-size:24px}.gallery-storage{padding:18px}.gallery-storage>div{width:100%}.storage-symbol{display:none}.gallery-tools{gap:10px}.image-details{padding:5px 10px 12px}.gallery-tabs button{padding:7px 12px}}
@media(prefers-reduced-motion:reduce){.gallery-card{transition:none}}
</style>
