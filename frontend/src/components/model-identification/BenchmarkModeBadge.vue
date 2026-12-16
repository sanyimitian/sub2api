<template>
  <span class="inline-block rounded bg-gray-100 px-2 py-0.5 text-xs font-normal text-gray-600 dark:bg-dark-700 dark:text-gray-300" data-testid="evaluation-mode" :title="t(mode === 'gemini' ? 'modelBenchmark.geminiHint' : mode === 'claude_code' ? 'modelBenchmark.claudeCodeHint' : 'modelBenchmark.protocol')">{{ t(`modelBenchmark.modes.${mode || 'responses'}`) }}</span>
  <span v-if="requestMode && (!mode || mode === 'responses')" class="ml-1 inline-block text-xs font-normal text-gray-500 dark:text-gray-400" data-testid="request-mode">{{ t(`modelBenchmark.requestModes.${requestMode}`) }}</span>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { EvaluationMode, RequestMode } from '@/api/admin/model-benchmarks'
defineProps<{ mode?: EvaluationMode; requestMode?: RequestMode }>()
const { t } = useI18n()
</script>
