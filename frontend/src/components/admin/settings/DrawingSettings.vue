<template>
  <section class="card" data-testid="drawing-settings">
    <div class="border-b border-gray-100 px-6 py-4 dark:border-dark-700"><h2 class="text-lg font-semibold text-gray-900 dark:text-white">{{ t('drawing.adminTitle') }}</h2><p class="mt-1 text-sm text-gray-500">{{ t('drawing.adminDescription') }}</p></div>
    <div class="space-y-4 p-6">
      <div class="flex items-center justify-between gap-5">
        <div><label for="drawing-enabled" class="font-medium text-gray-900 dark:text-white">{{ t('drawing.enabledLabel') }}</label><p id="drawing-enabled-hint" class="mt-1 text-sm text-gray-500">{{ t('drawing.enabledHint') }}</p></div>
        <div class="flex items-center gap-3"><span class="whitespace-nowrap text-sm">{{ t(enabled ? 'drawing.enabledYes' : 'drawing.enabledNo') }}</span><Toggle id="drawing-enabled" v-model="enabled" :disabled="loading || saving || !loaded" :aria-label="t('drawing.enabledLabel')" aria-describedby="drawing-enabled-hint" /></div>
      </div>
      <label class="block border-t border-gray-100 pt-4 text-sm dark:border-dark-700"><span class="mb-2 block">{{ t('drawing.quota') }}</span><input v-model.number="quota" type="number" min="1" max="102400" step="1" class="input max-w-xs" :disabled="loading || saving || !loaded" /></label>
      <p class="text-xs text-gray-500">{{ t('drawing.quotaHint') }}</p><p v-if="error" role="alert" class="text-sm text-red-500">{{ error }}</p>
      <button type="button" class="btn btn-primary" :disabled="loading || saving || !loaded || !Number.isInteger(quota) || quota < 1 || quota > 102400" @click="save">{{ t(saving ? 'drawing.loading' : 'drawing.save') }}</button>
    </div>
  </section>
</template>
<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { drawingAPI, drawingError } from '@/api/drawing'
import { useAppStore } from '@/stores/app'
import Toggle from '@/components/common/Toggle.vue'
import { clearDrawingCache } from '@/utils/drawingCache'
const { t } = useI18n()
const app = useAppStore()
const quota = ref(100)
const enabled = ref(false)
const loaded = ref(false)
const loading = ref(true)
const saving = ref(false)
const error = ref('')
onMounted(async () => {
  try { const settings = await drawingAPI.settings(); quota.value = settings.storage_mb; enabled.value = settings.enabled; loaded.value = true }
  catch (e) { error.value = drawingError(e) } finally { loading.value = false }
})
async function save() {
  if (!loaded.value || saving.value) return
  saving.value = true; error.value = ''
  try {
    await drawingAPI.saveSettings(quota.value, enabled.value)
    clearDrawingCache()
    app.clearPublicSettingsCache()
    await app.fetchPublicSettings(true)
    if (app.cachedPublicSettings) app.cachedPublicSettings = { ...app.cachedPublicSettings, drawing_enabled: enabled.value }
    app.showSuccess(t('drawing.savedSettings'))
  } catch (e) { error.value = drawingError(e) } finally { saving.value = false }
}
</script>
