<template>
  <BaseDialog show :title="label(plan ? 'editPlan' : manual ? 'manual' : 'addPlan')" @close="close">
    <form class="space-y-4 text-sm" data-testid="plan-form" @submit.prevent="submit">
      <label class="block">
        <span class="label">{{ label('account') }}</span>
        <select v-model="account" class="input" required :disabled="!!plan || saving" @change="reset">
          <option :value="0" disabled>{{ label('choose') }}</option>
          <option v-for="item in targets" :key="item.id" :value="item.id">{{ platformNames[item.platform] }} · {{ item.name }} · #{{ item.id }}</option>
        </select>
      </label>
      <fieldset v-if="account" :disabled="saving" class="min-w-0 space-y-2">
        <legend class="flex w-full justify-between font-medium">
          {{ label('model') }}
          <span v-if="!plan" class="text-xs text-primary-600 dark:text-primary-400">{{ label('selected', { n: models.length }) }}</span>
        </legend>
        <div v-if="options.length && !plan" class="grid max-h-44 gap-2 overflow-auto sm:grid-cols-2">
          <label v-for="item in options" :key="item" class="flex min-w-0 cursor-pointer items-center gap-2 rounded-lg border p-2 font-mono text-xs"
            :class="selected.includes(item) ? 'border-primary-400 bg-primary-50 text-primary-700 dark:bg-primary-900/30 dark:text-primary-300' : 'border-gray-200 dark:border-dark-600'">
            <input v-model="selected" type="checkbox" :value="item" class="accent-primary-600" />
            <span class="break-all">{{ item }}</span>
          </label>
        </div>
        <div v-if="!plan" class="flex gap-2">
          <input v-model.trim="custom" class="input min-w-0 flex-1 font-mono" maxlength="200" :placeholder="label('custom')" :aria-label="label('custom')" @keydown.enter.prevent="addCustom" />
          <button type="button" class="btn btn-secondary btn-sm" :disabled="!validCustom" @click="addCustom">{{ label('addModel') }}</button>
        </div>
        <p v-if="custom && !validCustom" role="alert" class="text-xs text-red-600">{{ label('invalidModel') }}</p>
        <p v-if="!plan && !manual" class="text-xs text-gray-500 dark:text-gray-400">{{ label('selectHelp') }}</p>
        <p v-if="target?.platform === 'anthropic'" class="text-xs text-gray-500 dark:text-gray-400">{{ label('claudeVersion') }}</p>
        <label v-if="models.length === 1" class="block">
          <span class="label">{{ label('expected') }} · <span class="break-all font-mono">{{ models[0] }}</span></span>
          <input v-model.trim="expected[models[0]]" class="input" maxlength="200" :placeholder="label('same')" data-testid="expected" />
        </label>
        <details v-else-if="models.length > 1">
          <summary class="cursor-pointer text-xs text-gray-500 dark:text-gray-400">{{ label('expected') }} · {{ label('same') }}</summary>
          <label v-for="model in models" :key="model" class="mt-2 grid items-center gap-2 sm:grid-cols-2">
            <span class="break-all font-mono text-xs">{{ model }}</span>
            <input v-model.trim="expected[model]" class="input" :placeholder="model" maxlength="200" />
          </label>
        </details>
      </fieldset>
      <template v-if="!manual">
        <div class="grid gap-3 sm:grid-cols-3">
          <TestScheduleFields v-model="schedule" form-id="fp-plan" />
        </div>
        <label class="flex items-center gap-2"><Toggle v-model="enabled" :disabled="saving" />{{ t('admin.degradationTests.enabled') }}</label>
        <p class="text-xs leading-5 text-gray-500 dark:text-gray-400">{{ label('schedulesHelp', { zone: timezone }) }} {{ label('firstRun') }}</p>
      </template>
      <p v-if="models.length > 50" role="alert" class="text-red-600">{{ label('limit') }}</p>
      <p class="rounded-lg bg-amber-50 p-3 text-xs text-amber-800 dark:bg-amber-900/20 dark:text-amber-300">{{ label('cost', { n: models.length * 3 }) }}</p>
      <p v-if="error" role="alert" class="text-red-600">{{ label(error) }}</p>
      <div class="flex justify-end gap-2">
        <button type="button" class="btn btn-secondary" :disabled="saving" @click="close">{{ t('common.cancel') }}</button>
        <button type="submit" class="btn btn-primary" :disabled="!valid">
          {{ manual ? label('start') : plan ? t('common.save') : label('create', { n: models.length }) }}
        </button>
      </div>
    </form>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Toggle from '@/components/common/Toggle.vue'
import TestScheduleFields from './account/TestScheduleFields.vue'
import { platformNames } from './fingerprintGroups'
import { fingerprints, type FingerprintPlan, type FingerprintTarget, type FingerprintModel } from '@/api/admin/modelFingerprints'

const props = defineProps<{
  accountId: number
  manual?: boolean
  initial?: FingerprintModel
  plan?: FingerprintPlan
  plans: FingerprintPlan[]
  targets: FingerprintTarget[]
  timezone: string
  disabled: boolean
}>()
const emit = defineEmits<{ changed: [account: number]; close: [] }>()
const { t } = useI18n()
const label = (key: string, params = {}) => t('modelIdentification.fingerprint.' + key, params)
const account = ref(props.accountId)
const schedule = ref(props.plan?.cron_expression ?? '@every 1h')
const enabled = ref(props.plan?.enabled ?? true)
const selected = ref<string[]>([])
const custom = ref('')
const added = ref<string[]>([])
const expected = ref<Record<string, string>>(Object.create(null))
const saving = ref(false)
const error = ref('')
const target = computed(() => props.targets.find(item => item.id === account.value))
const existing = computed(() => new Set(props.manual ? [] : props.plans.filter(item => item.account_id === account.value).map(item => item.model)))
const options = computed(() => {
  const mapped = target.value?.models ?? []
  return [...new Set([...mapped, ...added.value])].filter(item => !existing.value.has(item))
})
const validCustom = computed(() => !!custom.value && !custom.value.includes('*') && !existing.value.has(custom.value) && !selected.value.includes(custom.value))
const models = computed(() => validCustom.value ? [...selected.value, custom.value] : selected.value)
const valid = computed(() => account.value && !saving.value && !props.disabled && (props.manual || schedule.value)
  && (!custom.value || validCustom.value) && models.value.length > 0 && models.value.length <= 50)

function reset() {
  custom.value = ''
  added.value = []
  selected.value = options.value.length === 1 ? [...options.value] : []
  expected.value = Object.create(null)
  error.value = ''
}

function addCustom() {
  if (!validCustom.value) return
  added.value.push(custom.value)
  selected.value.push(custom.value)
  custom.value = ''
}

function close() {
  if (!saving.value) emit('close')
}

async function submit() {
  if (!valid.value) return
  saving.value = true
  error.value = ''
  const items = models.value.map(model => ({ model, expected: expected.value[model] || '' }))
  try {
    if (props.manual) {
      await fingerprints.start(account.value, items)
    } else if (props.plan) {
      await fingerprints.updatePlan(props.plan.id, { account_id: account.value, ...items[0], cron_expression: schedule.value, enabled: enabled.value })
    } else {
      await fingerprints.createPlans(account.value, items, schedule.value, enabled.value)
    }
    emit('changed', account.value)
  } catch {
    error.value = props.manual ? 'failedStart' : 'planFailed'
  } finally {
    saving.value = false
  }
}

const initial = props.plan ?? props.initial
if (initial) {
  added.value = [initial.model]
  selected.value = [initial.model]
  if (initial.expected !== initial.model) expected.value[initial.model] = initial.expected
} else if (account.value) {
  reset()
}
</script>
