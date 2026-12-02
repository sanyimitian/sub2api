<template>
  <div ref="container" class="drawing-image" :class="{ 'drawing-image-full': full }">
    <img v-if="src" :src="src" :alt="asset.prompt" :width="asset.width" :height="asset.height" decoding="async" @click="emit('preview', asset)" />
    <span v-else-if="error" class="text-xs text-gray-400">{{ t('drawing.imageMissing') }}</span>
    <span v-else class="h-5 w-5 animate-spin rounded-full border-2 border-gray-200 border-t-indigo-400"></span>
  </div>
</template>
<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { drawingAPI, type DrawingAsset } from '@/api/drawing'
import { readDrawingCache } from '@/utils/drawingCache'
const props = defineProps<{ asset: DrawingAsset; full?: boolean }>()
const emit = defineEmits<{ preview: [asset: DrawingAsset] }>()
const { t } = useI18n()
const container = ref<HTMLElement>()
const cached = readDrawingCache<Blob>(`image:${props.asset.id}:${props.full ? 'full' : 'thumb'}`)
const src = ref(cached ? URL.createObjectURL(cached) : '')
const error = ref(false)
let alive = true
let observer: IntersectionObserver | undefined
let loading = !!cached
async function load() {
  if (loading) return
  loading = true
  try {
    const blob = await drawingAPI.image(props.asset.id, !props.full)
    if (alive) src.value = URL.createObjectURL(blob)
  } catch { if (alive) error.value = true }
  finally { loading = false }
}
watch(() => props.asset, () => {
  if (error.value) { error.value = false; void load() }
})
onMounted(() => {
  if (src.value) return
  if (props.full || !('IntersectionObserver' in window)) { void load(); return }
  observer = new IntersectionObserver(entries => {
    if (entries.some(entry => entry.isIntersecting)) { observer?.disconnect(); void load() }
  }, { rootMargin: '200px' })
  if (container.value) observer.observe(container.value)
})
onBeforeUnmount(() => { alive = false; observer?.disconnect(); if (src.value) URL.revokeObjectURL(src.value) })
</script>
<style scoped>
.drawing-image { display:flex; align-items:center; justify-content:center; width:100%; aspect-ratio:1; background:rgba(148,163,184,.08); overflow:hidden; border-radius:14px; }
.drawing-image img { width:100%; height:100%; object-fit:cover; cursor:zoom-in; }
.drawing-image-full { aspect-ratio:auto; height:70vh; background:transparent; }
.drawing-image-full img { object-fit:contain; cursor:default; }
</style>
