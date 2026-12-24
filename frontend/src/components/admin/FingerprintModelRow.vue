<template>
  <article class="border-t border-gray-100 text-xs dark:border-dark-700" :data-model="row.model">
    <div class="fp-grid fp-result border-l-[3px] py-3.5" :class="row.status === 'suspected' ? 'border-l-red-400 bg-red-50/50 dark:bg-red-900/10' : 'border-l-transparent'">
      <div class="min-w-0 space-y-1">
        <strong class="break-all font-mono">{{ row.model }}</strong>
        <p v-if="latest" class="text-gray-500 dark:text-gray-400">
          <time :datetime="latest.started_at" :title="date(latest.started_at)">{{ formatRelativeTime(latest.started_at) }}</time>
          · {{ label('duration', { seconds: (latest.duration_ms / 1000).toFixed(1) }) }}
        </p>
        <p v-if="row.expected !== row.model" class="break-all text-gray-500">{{ label('expected') }} · {{ row.expected }}</p>
      </div>
      <div>
        <span :class="'fp-' + row.status" class="inline-flex items-center gap-1 rounded-md bg-[var(--fp-tint)] px-2 py-1 font-medium">
          <Icon :name="row.status === 'normal' ? 'checkCircle' : row.status === 'suspected' || row.status === 'failed' ? 'exclamationTriangle' : 'clock'" size="xs" />
          {{ label(row.status) }}
        </span>
      </div>
      <div class="fp-match min-w-0">
        <template v-if="best">
          <div class="flex justify-between gap-2">
            <span class="break-all font-mono">{{ best.model }}</span>
            <strong :class="'fp-' + latest.status">{{ percent(best.probability) }}</strong>
          </div>
          <div v-if="best.probability != null" class="mt-1.5 h-1 overflow-hidden rounded bg-gray-100 dark:bg-dark-600">
            <div class="h-full rounded bg-[var(--fp-bar)]" :class="'fp-' + latest.status" :style="{ width: percent(best.probability) }" />
          </div>
        </template>
        <span v-else-if="row.previousExpectation" class="text-gray-500 dark:text-gray-400">{{ label('changedExpected') }}</span>
        <template v-else-if="latestReason">
          <p>{{ latestReason }}</p>
          <p v-if="latest.status === 'failed'" class="mt-1 text-gray-500 dark:text-gray-400">{{ label('current', { n: latest.completed }) }}</p>
        </template>
        <span v-else class="text-gray-500">—</span>
      </div>
      <div class="flex items-center gap-0.5" :aria-label="label('trend')">
        <span v-for="index in 12 - recent.length" :key="index" class="h-5 min-w-0 flex-1 rounded-sm bg-gray-100 dark:bg-dark-600" />
        <button v-for="run in recent" :key="run.id" class="h-5 min-w-0 flex-1 rounded-sm bg-[var(--fp-bar)] hover:opacity-70"
          :class="['fp-' + run.status, { 'outline outline-1 outline-offset-1': expanded && selected?.id === run.id }]"
          :title="date(run.started_at) + ' · ' + label(run.status)" :aria-label="date(run.started_at) + ' · ' + label(run.status)" @click="inspect(run)" />
      </div>
      <div class="min-w-0 break-words">
        <template v-if="plan">
          <p>{{ schedule }}</p>
          <p class="mt-1 text-gray-500 dark:text-gray-400">
            <template v-if="!plan.enabled">{{ label('paused') }}</template>
            <template v-else-if="plan.running">{{ label('running') }}</template>
            <time v-else-if="plan.next_run_at" :datetime="plan.next_run_at" :title="date(plan.next_run_at)">{{ label('next') }} {{ date(plan.next_run_at, true) }}</time>
          </p>
        </template>
        <button v-else-if="available" class="fp-link" :disabled="disabled" @click="emit('add', row)">+ {{ label('addPlan') }}</button>
        <span v-else>—</span>
      </div>
      <div class="flex flex-wrap justify-end gap-x-3 gap-y-1">
        <button v-if="available" class="fp-link" :disabled="disabled || running || plan?.running" @click="emit('run', row)">{{ label(latest ? 'retry' : 'start') }}</button>
        <button class="fp-link flex items-center gap-0.5" :aria-expanded="expanded" @click="expanded = !expanded">
          {{ label('details') }}<Icon name="chevronDown" size="xs" :class="{ 'rotate-180': expanded }" />
        </button>
        <button class="font-medium text-red-600 hover:underline disabled:opacity-50 dark:text-red-400"
          :disabled="disabled || row.status === 'running'" @click="emit('deleteModel')">{{ t('common.delete') }}</button>
      </div>
    </div>
    <div v-if="expanded" class="space-y-3 bg-gray-50 px-4 py-4 dark:bg-dark-900/60">
      <div v-if="plan" class="flex flex-wrap items-center gap-3">
        <strong>{{ label('plans') }} #{{ plan.id }}</strong>
        <label class="flex items-center gap-2">
          <Toggle :model-value="plan.enabled" :disabled="disabled || (!available && !plan.enabled)" :aria-label="t('admin.intelligenceStatus.toggleSchedule', { model: row.model })" @update:model-value="emit('toggle', plan, $event)" />
          {{ t(plan.enabled ? 'admin.intelligenceStatus.enabled' : 'admin.intelligenceStatus.disabled') }}
        </label>
        <button v-if="available" class="fp-link" :disabled="disabled || plan.running" @click="emit('edit', plan)">{{ t('common.edit') }}</button>
        <button class="text-red-600 disabled:opacity-50 dark:text-red-400" :disabled="disabled || plan.running" @click="emit('remove', plan)">{{ label('deletePlan') }}</button>
      </div>
      <div v-if="selected" class="grid gap-4 md:grid-cols-2">
        <div class="min-w-0 space-y-1.5 break-all">
          <select :value="selected.id" class="input !py-1.5 !text-xs" :aria-label="label('history')" @change="selectedId = ($event.target as HTMLSelectElement).value">
            <option v-for="run in row.runs" :key="run.id" :value="run.id">
              {{ date(run.started_at) }} · {{ label(run.status) }} · {{ label(run.scheduled ? 'scheduled' : 'manual') }}
            </option>
          </select>
          <p>{{ label('upstream') }} · {{ selected.upstream_model || '—' }}</p>
          <p>{{ label('expected') }} · {{ selected.expected }} <span v-if="selected.candidates?.length"> · {{ label('rank') }} {{ selected.expected_rank ? '#' + selected.expected_rank : label('unavailable') }}</span></p>
          <p>{{ label('current', { n: selected.completed }) }} · {{ label('duration', { seconds: (selected.duration_ms / 1000).toFixed(1) }) }}</p>
          <p v-if="selected.bank">{{ label('bank') }} · {{ date(selected.bank) }}</p>
          <p v-if="selectedReason" :class="'fp-' + selected.status">{{ selectedReason }}</p>
        </div>
        <ol v-if="selected.candidates?.length" class="space-y-1.5" :aria-label="label('ranked')">
          <li v-for="(candidate, index) in selected.candidates" :key="candidate.model" class="relative flex items-center justify-between gap-2 overflow-hidden rounded bg-white px-2 py-1.5 font-mono dark:bg-dark-700">
            <span class="absolute inset-y-0 left-0 bg-current opacity-10" :class="index ? 'text-gray-500' : 'fp-' + selected.status" :style="{ width: percent(candidate.probability ?? 0) }" />
            <span class="relative break-all">{{ candidate.model }}</span>
            <span class="relative">{{ percent(candidate.probability) }}</span>
          </li>
        </ol>
      </div>
      <p v-else class="text-gray-500">{{ label('noPlanHistory') }}</p>
    </div>
  </article>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import Toggle from '@/components/common/Toggle.vue'
import { formatRelativeTime } from '@/utils/format'
import type { FingerprintPlan, FingerprintRun } from '@/api/admin/modelFingerprints'
import type { FingerprintRow } from './fingerprintGroups'

const props = defineProps<{ row: FingerprintRow; available: boolean; disabled: boolean; running: boolean; timezone: string }>()
const emit = defineEmits<{
  add: [row: FingerprintRow]
  run: [row: FingerprintRow]
  edit: [plan: FingerprintPlan]
  remove: [plan: FingerprintPlan]
  deleteModel: []
  toggle: [plan: FingerprintPlan, enabled: boolean]
}>()
const { t, locale } = useI18n()
const label = (key: string, params = {}) => t('modelIdentification.fingerprint.' + key, params)
const percent = (value: number | null) => value == null ? '—' : (value * 100).toFixed(1) + '%'
const date = (value: string, short = false) => new Date(value).toLocaleString(locale.value, {
  timeZone: props.timezone && props.timezone !== 'Local' ? props.timezone : undefined,
  ...(short ? { month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit', hour12: false } as const : {})
})
const expanded = ref(false)
const selectedId = ref('')
const plan = computed(() => props.row.plan)
const latest = computed(() => props.row.runs[0])
const best = computed(() => props.row.previousExpectation ? undefined : latest.value?.candidates?.[0])
const recent = computed(() => props.row.runs.slice(0, 12).reverse())
const selected = computed(() => props.row.runs.find(run => run.id === selectedId.value) ?? latest.value)
const latestReason = computed(() => reasonText(latest.value))
const selectedReason = computed(() => reasonText(selected.value))
const schedule = computed(() => {
  const expression = plan.value?.cron_expression || ''
  const match = expression.match(/^@every\s+(\d+)(m|h)$/)
  if (!match) return expression
  const days = match[2] === 'h' && Number(match[1]) % 24 === 0
  const unit = days ? 'days' : match[2] === 'h' ? 'hours' : 'minutes'
  return t('admin.degradationTests.intervalSummary', {
    value: days ? Number(match[1]) / 24 : match[1], unit: t('admin.degradationTests.' + unit)
  })
})

function reasonText(run?: FingerprintRun) {
  // Older scheduled runs may still carry the retired scheduling warning.
  if (!run?.reason || run.reason === 'unschedulable') return ''
  const status = run.http_status
  let reason = run.reason
  if (reason === 'upstream' && status) {
    if (status >= 500) reason = 'upstreamUnavailable'
    else if (status === 429) reason = 'rateLimit'
    else if (status === 401 || status === 403) reason = 'denied'
    else if (status === 200) reason = 'incomplete'
  }
  const message = label('reason.' + reason)
  return status ? message + ' · HTTP ' + status : message
}

function inspect(run: FingerprintRun) {
  selectedId.value = run.id
  expanded.value = true
}
</script>
