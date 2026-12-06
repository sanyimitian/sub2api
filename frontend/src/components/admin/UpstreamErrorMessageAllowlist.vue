<template>
  <section class="space-y-3 rounded-lg border border-gray-200 p-4 dark:border-dark-600" :aria-busy="loading || saving">
    <label for="upstream-error-message-allowlist" class="block text-sm font-medium text-gray-900 dark:text-white">
      {{ t('admin.errorPassthrough.allowlist.title') }}
    </label>
    <p class="text-sm text-gray-500 dark:text-gray-400">
      {{ t('admin.errorPassthrough.allowlist.description') }}
    </p>
    <p v-if="loadFailed" role="alert" class="text-sm text-red-600 dark:text-red-400">
      {{ t('admin.errorPassthrough.allowlist.loadFailed') }}
      <button type="button" class="ml-2 underline" @click="load">
        {{ t('admin.errorPassthrough.allowlist.reload') }}
      </button>
    </p>
    <textarea
      id="upstream-error-message-allowlist"
      v-model="input"
      class="input w-full"
      rows="5"
      :disabled="!loaded || loading || saving"
      :placeholder="t('admin.errorPassthrough.allowlist.placeholder')"
      aria-describedby="upstream-error-message-allowlist-hint"
    />
    <div class="flex flex-wrap items-center justify-between gap-3">
      <p id="upstream-error-message-allowlist-hint" class="text-xs text-gray-500 dark:text-gray-400">
        {{ t('admin.errorPassthrough.allowlist.hint') }}
      </p>
      <button type="button" class="btn btn-primary btn-sm" :disabled="!loaded || loading || saving" @click="save">
        {{ t(saving ? 'common.saving' : 'admin.errorPassthrough.allowlist.save') }}
      </button>
    </div>
  </section>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import { useAppStore } from '@/stores/app'

const { t } = useI18n()
const appStore = useAppStore()
const input = ref('')
const loading = ref(true)
const loaded = ref(false)
const loadFailed = ref(false)
const saving = ref(false)

async function load() {
  loading.value = true
  loaded.value = false
  loadFailed.value = false
  try {
    const settings = await adminAPI.errorPassthrough.getMessageAllowlist()
    input.value = settings.messages.join('\n')
    loaded.value = true
  } catch {
    loadFailed.value = true
  } finally {
    loading.value = false
  }
}

async function save() {
  if (!loaded.value || loading.value || saving.value) return
  const messages = [...new Set(input.value.split('\n').map(line => line.trim()).filter(Boolean))]
  if (messages.length > 200 || messages.some(message => [...message].length > 2000 || message.includes('\r'))) {
    appStore.showError(t('admin.errorPassthrough.allowlist.invalid'))
    return
  }
  saving.value = true
  try {
    const settings = await adminAPI.errorPassthrough.saveMessageAllowlist(messages)
    input.value = settings.messages.join('\n')
    appStore.showSuccess(t('admin.errorPassthrough.allowlist.saved'))
  } catch {
    appStore.showError(t('admin.errorPassthrough.allowlist.saveFailed'))
  } finally {
    saving.value = false
  }
}

onMounted(load)
</script>
