<template>
  <BaseDialog :show="true" :title="t('admin.users.receiptConfirmation')" width="extra-wide" @close="close">
    <div class="space-y-4 text-sm text-gray-700 dark:text-gray-200">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <p class="max-w-2xl text-gray-500 dark:text-gray-400">
          {{ t(editing ? 'admin.users.receiptConfigHint' : 'admin.users.receiptHint') }}
        </p>
        <button v-if="!editing && stats?.recipients && !errorMessage" type="button" class="btn btn-secondary" :disabled="busy" @click="editBindings">
          {{ t('admin.users.receiptConfig') }}
        </button>
      </div>

      <form v-if="editing" class="space-y-4" @submit.prevent="saveBindings">
        <div class="grid gap-4 sm:grid-cols-3">
          <label v-for="binding in draft" :key="binding.recipient" class="space-y-2">
            <span class="font-medium">{{ binding.recipient }}</span>
            <input v-model.trim="binding.email" type="email" :required="!!binding.previous_email" maxlength="254" class="input" :disabled="saving" />
            <span class="block text-xs text-gray-500 dark:text-gray-400">
              {{ binding.updated_by
                ? t('admin.users.receiptUpdated', { id: binding.updated_by, time: dateTime(binding.updated_at) })
                : t(binding.previous_email ? 'admin.users.receiptDefault' : 'admin.users.receiptUnmatched') }}
            </span>
          </label>
        </div>
        <div class="flex justify-end gap-2">
          <button type="button" class="btn btn-secondary" :disabled="saving" @click="cancelEdit">{{ t('common.cancel') }}</button>
          <button type="submit" class="btn btn-primary" :disabled="saving || !changed">{{ t(saving ? 'common.saving' : 'common.save') }}</button>
        </div>
      </form>

      <template v-else>
        <div class="flex flex-wrap items-center gap-1.5 sm:gap-3">
          <div class="inline-flex rounded-lg bg-gray-100 p-1 dark:bg-dark-900">
            <button
              v-for="tab in tabs" :key="tab.value" type="button" :disabled="busy"
              :aria-pressed="status === tab.value"
              class="rounded-md px-1.5 py-1.5 font-medium transition-colors sm:px-3"
              :class="status === tab.value ? 'bg-white text-primary-700 shadow-sm dark:bg-dark-700 dark:text-primary-300' : 'text-gray-500 hover:text-gray-900 dark:text-gray-400 dark:hover:text-white'"
              @click="status = tab.value; load(1)"
            >{{ t(tab.label) }}</button>
          </div>
          <select v-model="recipient" :aria-label="t('admin.users.receiptRecipient')" class="input w-auto !px-2 sm:!px-4" :disabled="busy" @change="load(1)">
            <option value="">{{ t('admin.users.allRecipients') }}</option>
            <option v-for="b in stats?.recipients" :key="b.recipient" :value="b.recipient">
              {{ b.recipient }}{{ b.recipient === stats?.viewer_recipient ? t('admin.users.receiptMe') : '' }}
            </option>
          </select>
          <button type="button" class="btn btn-secondary ml-auto px-2" :disabled="busy" :aria-label="t('common.refresh')" @click="load(page)">
            <Icon name="refresh" size="sm" :class="{ 'animate-spin': loading }" />
          </button>
        </div>

        <p v-if="errorMessage" role="alert" class="py-8 text-center text-red-600 dark:text-red-400">{{ errorMessage }}</p>
        <p v-else-if="!stats || !stats.items.length" class="py-10 text-center text-gray-500">{{ t(loading ? 'common.loading' : 'admin.users.noRecharges') }}</p>
        <div v-else :aria-busy="loading" class="divide-y divide-gray-100 border-y border-gray-200 dark:divide-dark-700 dark:border-dark-600">
          <div class="receipt-grid hidden py-2 text-xs text-gray-500 dark:text-gray-400 lg:grid">
            <span>{{ t('admin.users.receiptUser') }}</span>
            <span>{{ t('admin.users.receiptOperator') }}</span>
            <span>{{ t('admin.users.receiptRecipient') }}</span>
            <span class="text-right">{{ t('admin.users.depositAmount') }}</span>
            <span>{{ t('admin.users.receiptState') }}</span>
          </div>
          <div v-for="item in stats.items" :key="item.id" class="receipt-grid grid grid-cols-2 items-center gap-y-2 py-3">
            <div class="col-span-2 min-w-0 lg:col-span-1">
              <div class="break-all font-medium">{{ item.user_email }} <span class="font-normal text-gray-500">#{{ item.user_id }}</span></div>
              <div class="text-xs text-gray-500 dark:text-gray-400">{{ dateTime(item.created_at) }} · #{{ item.id }}</div>
              <div v-if="item.notes" class="mt-1 break-words text-xs">{{ item.notes }}</div>
            </div>
            <div>
              <span class="text-xs text-gray-500 lg:hidden">{{ t('admin.users.receiptOperator') }} </span>
              {{ item.operator_id ? '#' + item.operator_id : '—' }}
            </div>
            <div class="text-right lg:text-left">
              <strong>{{ item.recipient }}</strong>
              <span class="ml-1 text-xs text-gray-500 dark:text-gray-400">{{ platformLabel(item.platform) }}</span>
            </div>
            <div class="font-semibold tabular-nums lg:text-right">{{ money(item.amount) }}</div>
            <div class="text-right lg:text-left">
              <span :class="item.receipt_status === 'pending' ? 'text-amber-700 dark:text-amber-400' : 'text-emerald-700 dark:text-emerald-400'">
                {{ t(`admin.users.receiptStates.${item.receipt_status}`) }}
              </span>
              <div class="text-pretty text-xs text-gray-500 dark:text-gray-400">
                <template v-if="item.receipt_status === 'pending'">{{ t('admin.users.receiptDue', { time: dateTime(item.auto_confirm_at) }) }}</template>
                <template v-else-if="item.confirmed_at">{{ dateTime(item.confirmed_at) }} {{ item.confirmed_by ? '#' + item.confirmed_by : '' }}</template>
              </div>
            </div>
            <button
              v-if="item.receipt_status === 'pending' && item.recipient === stats.viewer_recipient"
              type="button" class="btn btn-primary col-span-2 px-3 py-1.5 lg:col-span-1 lg:justify-self-end"
              :disabled="busy" @click="selected = item"
            >{{ t('admin.users.confirmReceipt') }}</button>
          </div>
        </div>
        <div v-if="stats && !errorMessage" class="flex items-center justify-end gap-3 tabular-nums">
          <span class="mr-auto">{{ stats.total }} {{ t('admin.users.rechargeCountUnit') }} · {{ money(stats.amount) }}</span>
          <button type="button" class="btn btn-secondary px-2 py-1" :aria-label="t('admin.users.receiptPrevious')" :disabled="busy || page <= 1" @click="load(page - 1)">‹</button>
          {{ page }} / {{ pages }}
          <button type="button" class="btn btn-secondary px-2 py-1" :aria-label="t('admin.users.receiptNext')" :disabled="busy || page >= pages" @click="load(page + 1)">›</button>
        </div>
      </template>
    </div>
  </BaseDialog>
  <ConfirmDialog
    :show="!!selected" :title="t('admin.users.confirmReceipt')"
    :message="selected ? t('admin.users.receiptPrompt', { recipient: selected.recipient, user: selected.user_email, amount: money(selected.amount), platform: platformLabel(selected.platform) }) : ''"
    @cancel="selected = null" @confirm="confirm"
  />
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import type { ManualRechargeRecord, ManualRechargeStats, ReceiptBinding } from '@/api/admin/users'
import BaseDialog from '@/components/common/BaseDialog.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import { useAppStore } from '@/stores/app'
import { extractApiErrorMessage } from '@/utils/apiError'

const emit = defineEmits<{ close: [] }>()
const { t } = useI18n()
const app = useAppStore()
const tabs = [
  { value: 'all', label: 'common.all' },
  { value: 'pending', label: 'admin.users.receiptStates.pending' },
  { value: 'credited', label: 'admin.users.receiptCredited' }
] as const
const status = ref<typeof tabs[number]['value']>('all')
const recipient = ref('')
const stats = ref<ManualRechargeStats | null>(null)
const page = ref(1)
const pages = computed(() => Math.max(1, Math.ceil((stats.value?.total ?? 0) / 20)))
const selected = ref<ManualRechargeRecord | null>(null)
const editing = ref(false)
const draft = ref<(ReceiptBinding & { previous_email: string })[]>([])
const changed = computed(() => draft.value.some(b => b.email.toLowerCase() !== b.previous_email))
const loading = ref(false)
const saving = ref(false)
const busy = computed(() => loading.value || saving.value)
const errorMessage = ref('')
const format = new Intl.NumberFormat(undefined, { minimumFractionDigits: 2, maximumFractionDigits: 8 })
const money = (amount: number) => '$' + format.format(amount)
const dateTime = (time: string) => new Date(time).toLocaleString(undefined, { dateStyle: 'short', timeStyle: 'short' })
const platformLabel = (platform: string) => t(`admin.users.${platform === 'other' ? 'otherPlatform' : platform}`)

async function load(next: number) {
  loading.value = true
  errorMessage.value = ''
  try {
    const data = await adminAPI.users.getManualRechargeStats({
      receipt_status: status.value, recipient: recipient.value, page: next, page_size: 20
    })
    if (!data.items.length && next > 1 && data.total <= (next - 1) * 20) {
      await load(Math.max(1, Math.ceil(data.total / 20)))
      return
    }
    stats.value = data
    page.value = next
  } catch (error) {
    // Retry the requested page, even if the previous filter was on a later one.
    page.value = next
    errorMessage.value = extractApiErrorMessage(error, t('admin.users.loadRechargeStatsFailed'))
  } finally {
    loading.value = false
  }
}

async function confirm() {
  const item = selected.value
  if (!item || busy.value) return
  selected.value = null
  saving.value = true
  try {
    await adminAPI.users.confirmManualRecharge(item.id)
    app.showSuccess(t('admin.users.receiptSuccess'))
  } catch (error) {
    app.showError(extractApiErrorMessage(error, t('common.error')))
  } finally {
    saving.value = false
    await load(page.value)
  }
}

function editBindings() {
  draft.value = (stats.value?.recipients ?? []).map(b => ({ ...b, previous_email: b.email }))
  editing.value = true
}

function cancelEdit() {
  editing.value = false
  load(page.value)
}

async function saveBindings() {
  if (busy.value || !changed.value) return
  saving.value = true
  try {
    await adminAPI.users.updateReceiptBindings(draft.value.map(({ recipient, email, previous_email }) => ({ recipient, email, previous_email })))
    app.showSuccess(t('common.saved'))
    editing.value = false
    await load(page.value)
  } catch (error) {
    app.showError(extractApiErrorMessage(error, t('common.error')))
  } finally {
    saving.value = false
  }
}

function close() {
  if (!saving.value) emit('close')
}

function refreshIfIdle() {
  if (!document.hidden && !busy.value && !editing.value && !selected.value) {
    void load(page.value)
  }
}

let refreshTimer: ReturnType<typeof setInterval>
onMounted(() => {
  void load(1)
  refreshTimer = setInterval(refreshIfIdle, 60_000)
  document.addEventListener('visibilitychange', refreshIfIdle)
})
onUnmounted(() => {
  clearInterval(refreshTimer)
  document.removeEventListener('visibilitychange', refreshIfIdle)
})
</script>

<style scoped>
.receipt-grid {
  column-gap: 1rem;
}
@media (min-width: 1024px) {
  .receipt-grid {
    grid-template-columns: minmax(0, 1fr) 5rem 5rem minmax(6rem, auto) 12rem 6rem;
  }
}
</style>
