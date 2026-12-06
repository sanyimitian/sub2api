<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { loadSupportImage } from '@/api/support'
const props = defineProps<{ id: string; admin: boolean }>()
const { t } = useI18n()
const container = ref<HTMLElement>()
const src = ref('')
const failed = ref(false)
const preview = ref(false)
const close = ref<HTMLButtonElement>()
const controller = new AbortController()
let observer: IntersectionObserver | undefined
let loading = false
async function load() {
  if (loading || src.value) return
  loading = true; failed.value = false
  try {
    const blob = await loadSupportImage(props.admin, props.id, controller.signal)
    if (!controller.signal.aborted) src.value = URL.createObjectURL(blob)
  } catch { if (!controller.signal.aborted) failed.value = true }
  finally { loading = false }
}
onMounted(() => {
  if (!('IntersectionObserver' in window)) { void load(); return }
  observer = new IntersectionObserver(entries => {
    if (entries.some(e => e.isIntersecting)) { observer?.disconnect(); void load() }
  })
  if (container.value) observer.observe(container.value)
})
onBeforeUnmount(() => { controller.abort(); observer?.disconnect(); if (src.value) URL.revokeObjectURL(src.value) })
</script>
<template>
  <div ref="container" class="support-image">
    <button v-if="src" type="button" :aria-label="t('support.preview')" @click="preview = true; $nextTick(() => close?.focus())"><img :src="src" :alt="t('support.image')" /></button>
    <button v-else-if="failed" type="button" class="text-xs underline" @click="load">{{ t('support.imageRetry') }}</button>
    <span v-else class="text-xs opacity-60">{{ t('support.loading') }}</span>
    <Teleport to="body">
      <div v-if="preview" class="support-preview" role="dialog" aria-modal="true" :aria-label="t('support.preview')" @click.self="preview = false" @keydown.esc.stop="preview = false" @keydown.tab.prevent="close?.focus()">
        <button ref="close" type="button" class="support-preview-close" @click="preview = false">{{ t('support.close') }}</button>
        <img :src="src" :alt="t('support.image')" />
      </div>
    </Teleport>
  </div>
</template>
<style scoped>
.support-image { min-height:80px; min-width:140px; display:flex; align-items:center; justify-content:center; }
.support-image img { display:block; max-width:220px; max-height:220px; object-fit:contain; border-radius:10px; }
.support-preview { position:fixed; inset:0; z-index:120; background:#020617e8; display:flex; align-items:center; justify-content:center; padding:60px 20px 20px; }
.support-preview > img { max-height:85dvh; max-width:95vw; object-fit:contain; }
.support-preview-close { position:absolute; right:24px; top:20px; color:white; padding:8px 16px; border:1px solid #ffffff50; border-radius:10px; }
</style>
