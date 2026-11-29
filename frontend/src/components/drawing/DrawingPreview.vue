<template>
  <Teleport to="body">
    <div v-if="asset" ref="dialog" role="dialog" aria-modal="true" :aria-label="t('drawing.preview')" tabindex="-1" class="fixed inset-0 z-[100] flex items-center justify-center bg-black/80 p-5 backdrop-blur-sm" @click.self="emit('close')" @keydown.esc="emit('close')" @keydown.tab.prevent="cycleFocus">
      <div class="w-full max-w-5xl">
        <div class="mb-3 flex items-center justify-between text-white">
          <span class="text-sm">{{ asset.model }} · {{ asset.width }} × {{ asset.height }}</span>
          <div class="flex gap-3"><button ref="downloadButton" type="button" class="rounded-lg px-3 py-2 hover:bg-white/10" @click="download">{{ t('drawing.download') }}</button><button ref="closeButton" type="button" :aria-label="t('drawing.close')" class="rounded-lg p-2 hover:bg-white/10" @click="emit('close')"><Icon name="x" /></button></div>
        </div>
        <DrawingImage :key="asset.id" :asset="asset" full />
        <p class="mt-4 max-h-20 overflow-auto text-center text-sm text-white/70">{{ asset.prompt }}</p>
      </div>
    </div>
  </Teleport>
</template>
<script setup lang="ts">
import { nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import DrawingImage from './DrawingImage.vue'
import { drawingAPI, drawingError, type DrawingAsset } from '@/api/drawing'
import { useAppStore } from '@/stores/app'
const props = defineProps<{ asset: DrawingAsset | null }>()
const emit = defineEmits<{ close: [] }>()
const { t } = useI18n()
const app = useAppStore()
const dialog = ref<HTMLElement>()
const closeButton = ref<HTMLButtonElement>()
const downloadButton = ref<HTMLButtonElement>()
let previous: HTMLElement | null = null
watch(() => props.asset, async asset => {
  if (asset) { previous = document.activeElement as HTMLElement; await nextTick(); closeButton.value?.focus() }
  else previous?.focus()
})
onBeforeUnmount(() => previous?.focus())
function cycleFocus() { (document.activeElement === closeButton.value ? downloadButton : closeButton).value?.focus() }
async function download() {
  if (!props.asset) return
  try {
    const asset = props.asset
    const blob = await drawingAPI.image(asset.id)
    const url = URL.createObjectURL(blob)
    const link = document.createElement('a'); link.href = url; link.download = `${asset.id}.${asset.content_type.split('/')[1] || 'png'}`
    link.click(); setTimeout(() => URL.revokeObjectURL(url), 1000)
  } catch (error) { app.showError(drawingError(error)) }
}
</script>
