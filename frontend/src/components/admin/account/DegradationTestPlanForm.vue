<template>
  <form class="space-y-4" @submit.prevent="submit">
    <div class="grid gap-4 sm:grid-cols-2">
      <div>
        <label :for="`${formId}-model`" class="mb-1 block text-sm font-medium">{{ t('admin.degradationTests.model') }}</label>
        <input :id="`${formId}-model`" v-model="form.model_id" :list="`${formId}-models`" class="input w-full" required maxlength="100" :placeholder="t('admin.degradationTests.modelPlaceholder')">
        <datalist :id="`${formId}-models`">
          <option v-for="model in modelOptions" :key="String(model.value)" :value="String(model.value)">{{ model.label }}</option>
        </datalist>
        <p class="mt-1 text-xs text-gray-500">{{ t('admin.degradationTests.modelHelp') }}</p>
      </div>
      <div>
        <label :for="`${formId}-effort`" class="mb-1 block text-sm font-medium">{{ t('admin.degradationTests.reasoningEffort') }}</label>
        <select :id="`${formId}-effort`" v-model="form.reasoning_effort" class="input w-full" data-testid="reasoning-effort">
          <option v-for="effort in reasoningEfforts" :key="effort" :value="effort">{{ t(`admin.degradationTests.effort.${effort || 'default'}`) }}</option>
        </select>
        <p class="mt-1 text-xs text-gray-500">{{ t('admin.degradationTests.reasoningEffortHelp') }}</p>
      </div>
      <TestScheduleFields v-model="form.cron_expression" :form-id="formId" />
      <div class="sm:col-span-2">
        <div class="mb-1 flex items-center justify-between gap-2">
          <label :for="`${formId}-prompt`" class="text-sm font-medium">{{ t('admin.degradationTests.prompt') }}</label>
          <button type="button" class="text-xs text-primary-600 hover:underline" @click="form.prompt = DEFAULT_DEGRADATION_TEST_PROMPT">{{ t('admin.degradationTests.resetPrompt') }}</button>
        </div>
        <textarea :id="`${formId}-prompt`" v-model="form.prompt" rows="5" required maxlength="20000" class="input w-full resize-y" :placeholder="DEFAULT_DEGRADATION_TEST_PROMPT" />
        <p class="mt-1 text-xs text-gray-500">{{ t('admin.degradationTests.promptHelp') }}</p>
      </div>
      <div>
        <label :for="`${formId}-timeout`" class="mb-1 block text-sm font-medium">{{ t('admin.degradationTests.timeoutMinutes') }}</label>
        <input :id="`${formId}-timeout`" v-model.number="timeoutMinutes" data-testid="timeout-minutes" type="number" min="1" max="30" step="any" required class="input w-full">
        <p class="mt-1 text-xs text-gray-500">{{ t('admin.degradationTests.timeoutHelp') }}</p>
      </div>
      <div>
        <label :for="`${formId}-retention`" class="mb-1 block text-sm font-medium">{{ t('admin.degradationTests.maxResults') }}</label>
        <input :id="`${formId}-retention`" class="input w-full bg-gray-50 dark:bg-dark-800" value="24" type="number" readonly>
        <p class="mt-1 text-xs text-gray-500">{{ t('admin.degradationTests.retentionHelp') }}</p>
      </div>
      <div class="space-y-3 self-center text-sm">
        <label class="flex items-center gap-2"><Toggle v-model="form.enabled" />{{ t('admin.degradationTests.enabled') }}</label>
      </div>
    </div>
    <p v-if="validationError" role="alert" class="text-sm text-red-600">{{ validationError }}</p>
    <div class="flex justify-end gap-2">
      <button type="button" class="btn btn-secondary" :disabled="busy" @click="emit('cancel')">{{ t('common.cancel') }}</button>
      <button type="submit" class="btn btn-primary" :disabled="busy || !form.model_id.trim() || !form.prompt.trim()">{{ busy ? t('common.loading') : t('common.save') }}</button>
    </div>
  </form>
</template>

<script setup lang="ts">
import { getCurrentInstance, reactive, ref } from 'vue'
import TestScheduleFields from './TestScheduleFields.vue'
import { useI18n } from 'vue-i18n'
import Toggle from '@/components/common/Toggle.vue'
import type { SelectOption } from '@/components/common/Select.vue'
import type { DegradationTestPlan, DegradationTestReasoningEffort } from '@/types'
import { DEFAULT_DEGRADATION_TEST_PROMPT } from '@/utils/degradationTestPreview'

export interface DegradationTestPlanFormValue {
  model_id: string
  reasoning_effort: DegradationTestReasoningEffort
  timeout_seconds: number
  cron_expression: string
  prompt: string
  max_results: number
  enabled: boolean
}

const props = defineProps<{ initial?: DegradationTestPlan; modelOptions: SelectOption[]; busy?: boolean }>()
const emit = defineEmits<{ submit: [value: DegradationTestPlanFormValue]; cancel: [] }>()
const { t } = useI18n()
const reasoningEfforts: DegradationTestReasoningEffort[] = ['', 'none', 'minimal', 'low', 'medium', 'high', 'xhigh']
const formId = `degradation-test-${getCurrentInstance()?.uid ?? 'form'}`
const validationError = ref('')
const timeoutMinutes = ref((props.initial?.timeout_seconds ?? 600) / 60)
const form = reactive<DegradationTestPlanFormValue>({
  model_id: props.initial?.model_id ?? '',
  reasoning_effort: props.initial?.reasoning_effort ?? '',
  timeout_seconds: props.initial?.timeout_seconds ?? 600,
  cron_expression: props.initial?.cron_expression ?? '@every 30m',
  prompt: props.initial ? (props.initial.prompt ?? '') : DEFAULT_DEGRADATION_TEST_PROMPT,
  max_results: 24,
  enabled: props.initial?.enabled ?? true
})

function submit() {
  validationError.value = ''
  const timeoutSeconds = Number(timeoutMinutes.value) * 60
  if (!Number.isInteger(timeoutSeconds) || timeoutSeconds < 60 || timeoutSeconds > 1800) {
    validationError.value = t('admin.degradationTests.invalidTimeout')
    return
  }
  const expression = form.cron_expression.trim()
  if (!expression) {
    validationError.value = t('admin.degradationTests.invalidInterval')
    return
  }
  if (!form.model_id.trim() || !form.prompt.trim()) {
    validationError.value = t('admin.degradationTests.invalidPlan')
    return
  }
  emit('submit', { ...form, timeout_seconds: timeoutSeconds, max_results: 24, model_id: form.model_id.trim(), cron_expression: expression })
}
</script>
