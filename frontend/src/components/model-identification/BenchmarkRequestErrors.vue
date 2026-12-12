<template>
  <div v-if="total !== undefined" class="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs tabular-nums" data-testid="benchmark-request-errors" :title="t('modelBenchmark.requestErrorHint')">
    <span :class="total ? 'font-medium text-amber-700 dark:text-amber-300' : 'text-gray-500 dark:text-gray-400'">{{ t('modelBenchmark.requestErrorCount', { count: total }) }}</span>
    <span v-for="(label, index) in labels" :key="index" class="whitespace-nowrap rounded bg-gray-100 px-1.5 py-0.5 text-gray-600 dark:bg-dark-700 dark:text-gray-300">{{ label }}</span>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { BenchmarkRequestErrors } from '@/api/admin/model-benchmarks'

const props = defineProps<{ result: BenchmarkRequestErrors }>()
const { t } = useI18n()
const total = computed(() => {
  const value = props.result.request_error_count
  return typeof value === 'number' && Number.isInteger(value) && value >= 0 && value <= 400 ? value : undefined
})
const labels = computed(() => {
  const details = props.result.request_error_details
  const items: string[] = []
  let remaining = total.value ?? 0
  for (const detail of Array.isArray(details) ? details.slice(0, remaining) : []) {
    if (!detail || !Number.isInteger(detail.count) || detail.count < 1 || detail.count > remaining) continue
    const status = detail.http_status
    let label: string
    if (detail.code === 'http_error' && typeof status === 'number' && Number.isInteger(status) && status >= 300 && status <= 599) {
      label = `HTTP ${status}`
    } else if (detail.code === 'request_error') label = t('modelBenchmark.requestErrorConnection')
    else if (detail.code === 'response_error') label = t('modelBenchmark.requestErrorResponse')
    else continue
    items.push(`${label} ×${detail.count}`)
    remaining -= detail.count
  }
  if (remaining) items.push(`${t('modelBenchmark.requestErrorOther')} ×${remaining}`)
  return items
})
</script>
