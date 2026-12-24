<template>
  <div>
    <label :for="`${formId}-mode`" class="mb-1 block text-sm font-medium">{{ t('admin.degradationTests.scheduleType') }}</label>
    <select :id="`${formId}-mode`" v-model="scheduleMode" class="input w-full">
      <option value="interval">{{ t('admin.degradationTests.interval') }}</option>
      <option value="cron">{{ t('admin.degradationTests.cronExpression') }}</option>
    </select>
  </div>
  <div v-if="scheduleMode === 'interval'" class="sm:col-span-2">
    <label :for="`${formId}-interval`" class="mb-1 block text-sm font-medium">{{ t('admin.degradationTests.runEvery') }}</label>
    <div class="flex gap-2">
      <input :id="`${formId}-interval`" v-model.number="intervalValue" type="number" min="1" step="1" :max="intervalMaximum" class="input min-w-0 flex-1" required>
      <select v-model="intervalUnit" class="input w-32" :aria-label="t('admin.degradationTests.intervalUnit')">
        <option value="m">{{ t('admin.degradationTests.minutes') }}</option>
        <option value="h">{{ t('admin.degradationTests.hours') }}</option>
        <option value="d">{{ t('admin.degradationTests.days') }}</option>
      </select>
    </div>
    <p class="mt-1 text-xs text-gray-500">{{ t('admin.degradationTests.intervalHelp') }}</p>
  </div>
  <div v-else class="sm:col-span-2">
    <label :for="`${formId}-cron`" class="mb-1 block text-sm font-medium">{{ t('admin.degradationTests.cronExpression') }}</label>
    <input :id="`${formId}-cron`" v-model="cron" class="input w-full font-mono" placeholder="*/30 * * * *" required maxlength="100">
    <p class="mt-1 text-xs text-gray-500">{{ t('admin.degradationTests.cronHelp') }}</p>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'

defineProps<{ formId: string }>()
const expression = defineModel<string>({ required: true })
const { t } = useI18n()
const initialInterval = expression.value.match(/^@every\s+(\d+)(m|h)$/)
const scheduleMode = ref<'interval' | 'cron'>(initialInterval ? 'interval' : 'cron')
const intervalValue = ref(initialInterval ? Number(initialInterval[1]) : 30)
const intervalUnit = ref(initialInterval?.[2] ?? 'm')
const intervalMaximum = computed(() => intervalUnit.value === 'd' ? 30 : intervalUnit.value === 'h' ? 720 : 43200)
const cron = ref(initialInterval ? '*/30 * * * *' : expression.value)

watch([scheduleMode, intervalValue, intervalUnit, cron], () => {
  if (scheduleMode.value === 'cron') {
    expression.value = cron.value.trim()
    return
  }
  const value = Number(intervalValue.value)
  if (!Number.isInteger(value) || value < 1 || value > intervalMaximum.value) {
    expression.value = ''
    return
  }
  expression.value = intervalUnit.value === 'd' ? `@every ${value * 24}h` : `@every ${value}${intervalUnit.value}`
}, { flush: 'sync' })
</script>
