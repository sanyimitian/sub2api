<template>
  <BaseDialog
    :show="visible"
    :title="t('auth.registrationIPLimitTitle')"
    width="narrow"
    @close="visible = false"
  >
    <p class="text-sm leading-6 text-gray-700 dark:text-gray-200">
      {{ t('auth.registrationIPLimitMessage') }}
    </p>
    <div
      v-if="contact"
      class="mt-4 select-text whitespace-pre-wrap break-words rounded-xl bg-gray-50 px-4 py-3 text-sm font-medium leading-7 text-gray-900 dark:bg-dark-800 dark:text-gray-100"
    >{{ contact }}</div>
    <template #footer>
      <button type="button" class="btn btn-primary" @click="visible = false">
        {{ t('common.confirm') }}
      </button>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { useAppStore } from '@/stores'

const { t } = useI18n()
const appStore = useAppStore()
const contact = computed(() => appStore.contactInfo?.trim())

// 第三方登录回调通过 URL 片段返回错误，普通注册和验证码请求通过 API 返回。
const params = new URLSearchParams(window.location.hash.slice(1))
const visible = ref(
  window.location.pathname.startsWith('/auth/') &&
  [params.get('error'), params.get('error_message')].includes('REGISTRATION_IP_LIMIT')
)
function showLimit() {
  visible.value = true
}
window.addEventListener('registration-ip-limit', showLimit)
onBeforeUnmount(() => window.removeEventListener('registration-ip-limit', showLimit))
</script>
