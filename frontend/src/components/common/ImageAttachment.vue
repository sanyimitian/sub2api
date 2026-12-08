<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'

const props = defineProps<{
  src: string
  name: string
  previewLabel: string
  removeLabel: string
  removeDisabled?: boolean
}>()
const emit = defineEmits<{ remove: [] }>()
const { t } = useI18n()
const dialog = ref<HTMLDialogElement>()
const thumbnail = ref<HTMLButtonElement>()
const closeButton = ref<HTMLButtonElement>()

function openPreview() {
  dialog.value?.showModal()
  closeButton.value?.focus()
}
function closePreview() {
  if (!dialog.value?.open) return
  dialog.value.close()
  thumbnail.value?.focus()
}
watch(() => props.src, closePreview)
onBeforeUnmount(() => { if (dialog.value?.open) dialog.value.close() })
</script>

<template>
  <div class="image-attachment">
    <button ref="thumbnail" type="button" class="image-attachment-thumbnail" :aria-label="`${previewLabel}：${name}`" :title="name" @click="openPreview">
      <img :src="src" :alt="name" />
    </button>
    <button type="button" class="image-attachment-remove" :disabled="removeDisabled" :aria-label="removeLabel" @click.stop="emit('remove')">×</button>
    <Teleport to="body">
      <dialog ref="dialog" class="image-attachment-preview" :aria-label="`${previewLabel}：${name}`" @click.self="closePreview" @cancel.prevent="closePreview" @keydown.esc.stop.prevent="closePreview" @keydown.tab.prevent="closeButton?.focus()">
        <button ref="closeButton" type="button" class="image-attachment-close" @click="closePreview">{{ t('common.close') }}</button>
        <img :src="src" :alt="name" />
      </dialog>
    </Teleport>
  </div>
</template>

<style scoped>
.image-attachment { position:relative; flex:0 0 64px; width:64px; height:64px; }
.image-attachment-thumbnail { display:block; width:100%; height:100%; padding:0; border:0; border-radius:10px; overflow:hidden; cursor:zoom-in; }
.image-attachment-thumbnail img { display:block; width:100%; height:100%; object-fit:cover; }
.image-attachment-remove { position:absolute; top:-6px; right:-6px; display:flex; align-items:center; justify-content:center; width:24px; height:24px; padding:0; border:1px solid var(--line,var(--support-line,#dfeaf4)); border-radius:50%; background:var(--surface,var(--support-card,#fff)); color:var(--ink,var(--support-text,#293b4b)); font-size:20px; line-height:1; }
.image-attachment-remove:disabled { opacity:.45; cursor:not-allowed; }
.image-attachment-preview { box-sizing:border-box; position:fixed; inset:0; width:100vw; height:100dvh; max-width:none; max-height:none; margin:0; padding:64px 20px 20px; border:0; background:#020617e8; }
.image-attachment-preview[open] { display:flex; align-items:center; justify-content:center; }
.image-attachment-preview > img { max-width:100%; max-height:100%; object-fit:contain; }
.image-attachment-close { position:absolute; top:16px; right:20px; padding:8px 16px; border:1px solid #ffffff80; border-radius:10px; background:transparent; color:#fff; }
button:focus-visible { outline:2px solid #679bc2; outline-offset:3px; }
</style>
