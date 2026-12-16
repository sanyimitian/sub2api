<template>
  <div class="space-y-2 text-sm">
    <label class="block space-y-1">
      <span>{{ t('modelBenchmark.evaluationMode') }}</span>
      <select :value="modelValue || 'responses'" name="evaluation_mode" class="input w-full" :disabled="disabled" @change="emit('update:modelValue', ($event.target as HTMLSelectElement).value as EvaluationMode)">
        <option value="responses">{{ t('modelBenchmark.modes.responses') }}</option>
        <option value="gemini">{{ t('modelBenchmark.modes.gemini') }}</option>
        <option value="claude_code">{{ t('modelBenchmark.modes.claude_code') }}</option>
      </select>
      <span class="block text-xs leading-5 text-gray-500">{{ t(modelValue === 'gemini' ? 'modelBenchmark.geminiHint' : modelValue === 'claude_code' ? 'modelBenchmark.claudeCodeHint' : 'modelBenchmark.protocol') }}</span>
    </label>
    <label v-if="!modelValue || modelValue === 'responses'" class="block space-y-1">
      <span>{{ t('modelBenchmark.requestMode') }}</span>
      <select :value="requestMode || 'auto'" name="request_mode" class="input w-full" :disabled="disabled" @change="emit('update:requestMode', ($event.target as HTMLSelectElement).value as RequestMode)">
        <option value="auto">{{ t('modelBenchmark.requestModes.auto') }}</option>
        <option value="stream">{{ t('modelBenchmark.requestModes.stream') }}</option>
        <option value="non_stream">{{ t('modelBenchmark.requestModes.non_stream') }}</option>
      </select>
      <span v-if="!requestMode || requestMode === 'auto'" class="block text-xs leading-5 text-gray-500">{{ t('modelBenchmark.requestModeHint') }}</span>
    </label>
    <div role="note" class="rounded-lg bg-blue-50 px-3 py-2 text-xs leading-5 text-blue-800 dark:bg-blue-900/20 dark:text-blue-200">
      <p class="font-medium">{{ t('modelBenchmark.modeGuide.title') }}</p>
      <ul class="mt-1 list-disc space-y-0.5 pl-4">
        <li>{{ t('modelBenchmark.modeGuide.responses') }}</li>
        <li>{{ t('modelBenchmark.modeGuide.gemini') }}</li>
        <li>{{ t('modelBenchmark.modeGuide.claude') }}</li>
      </ul>
      <p class="mt-1">{{ t('modelBenchmark.modeGuide.note') }}</p>
    </div>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { EvaluationMode, RequestMode } from '@/api/admin/model-benchmarks'
defineProps<{ modelValue?: EvaluationMode; requestMode?: RequestMode; disabled?: boolean }>()
const emit = defineEmits<{ 'update:modelValue': [value: EvaluationMode]; 'update:requestMode': [value: RequestMode] }>()
const { t } = useI18n()
</script>
