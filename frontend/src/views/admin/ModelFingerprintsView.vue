<template>
  <AppLayout>
    <div class="fp-page space-y-4 text-sm text-gray-800 dark:text-gray-100">
      <div class="flex flex-wrap items-center justify-between gap-3 pb-1">
        <div>
          <h1 class="flex items-center gap-3 text-xl font-semibold">
            {{ label('title') }} <span class="border-l pl-3 text-sm font-normal text-gray-500 dark:border-dark-600 dark:text-gray-400">Dubias</span>
          </h1>
          <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ label('summary', { accounts: groups.length, models: total }) }}</p>
        </div>
        <div class="flex flex-wrap items-center gap-2">
          <button class="btn btn-secondary btn-sm" :disabled="disabled" :aria-label="label('refresh')" :title="label('refresh')" @click="load">
            <Icon name="refresh" size="sm" :class="{ 'animate-spin': loading }" />
          </button>
          <button class="btn btn-secondary btn-sm" data-testid="manual" :disabled="disabled || running || !visibleTargets.length" @click="editor = { accountId: 0, manual: true }">{{ label('manual') }}</button>
          <button class="btn btn-primary btn-sm" data-testid="add-plan" :disabled="disabled || !visibleTargets.length" @click="editor = { accountId: 0 }">
            <Icon name="plus" size="sm" />{{ label('addPlan') }}
          </button>
        </div>
      </div>
      <div role="group" :aria-label="label('platformFilter')" class="inline-flex rounded-lg bg-gray-100 p-1 text-xs dark:bg-dark-700">
        <button v-for="option in platforms" :key="option" :aria-pressed="platform === option" :data-testid="'platform-' + option"
          class="rounded-md px-3 py-1.5 font-medium transition-colors"
          :class="platform === option ? 'bg-white text-primary-700 shadow-sm dark:bg-dark-800 dark:text-primary-400' : 'text-gray-500 hover:text-gray-900 dark:text-gray-400 dark:hover:text-white'"
          @click="platform = option">
          {{ option === 'all' ? label('allPlatforms') : platformNames[option] }}
        </button>
      </div>
      <p v-if="error || state.unsaved" role="alert" class="text-red-600 dark:text-red-400">{{ label(state.unsaved ? 'unsaved' : error) }}</p>
      <p v-if="!loading && !error && !visibleTargets.length" class="text-amber-600">{{ label('noAccounts') }}</p>
      <div v-if="state.current" role="status" class="flex flex-wrap items-center gap-3 rounded-xl bg-primary-50 p-4 dark:bg-primary-900/20">
        <Icon name="refresh" size="sm" class="animate-spin text-primary-500" />
        <div class="min-w-0 flex-1 break-all">
          <strong>{{ state.current.account_name }}</strong> · {{ state.current.model }}
          <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
            {{ label(state.current.scheduled ? 'scheduled' : 'manual') }} · {{ label('current', { n: state.current.completed }) }}
            <span v-if="state.current.remaining"> · {{ label('remaining', { n: state.current.remaining }) }}</span>
          </p>
        </div>
        <button class="btn btn-secondary btn-sm" :disabled="disabled" @click="cancel">{{ label(state.current.remaining ? 'stopAll' : 'stop') }}</button>
      </div>
      <div v-if="!groups.length" class="rounded-xl border border-dashed border-gray-300 px-4 py-14 text-center text-gray-500 dark:border-dark-600">
        <Icon name="server" size="lg" class="mx-auto mb-3 text-primary-500" />
        {{ label(loading ? 'loading' : 'empty') }}
        <p v-if="visibleTargets.length" class="mt-2 text-xs">{{ label('chooseFirst') }}</p>
      </div>
      <section v-for="group in groups" :key="group.id" :data-account="group.id" class="overflow-hidden rounded-2xl border border-gray-200 bg-white shadow-sm dark:border-dark-700 dark:bg-dark-800">
        <header class="flex flex-wrap items-center justify-between gap-3 px-4 py-3.5">
          <button class="flex min-w-0 flex-wrap items-center gap-2.5 text-left" :aria-expanded="isOpen(group.id)" @click="expanded[group.id] = !isOpen(group.id)">
            <Icon name="chevronDown" size="sm" class="text-gray-500 transition-transform" :class="{ '-rotate-90': !isOpen(group.id) }" />
            <span class="rounded-lg bg-primary-50 p-2 text-primary-600 dark:bg-primary-900/30 dark:text-primary-400"><Icon name="server" size="sm" /></span>
            <strong class="break-all">{{ group.name }}</strong>
            <span class="rounded-md px-2 py-0.5 text-xs font-medium"
              :class="group.platform === 'anthropic' ? 'bg-orange-50 text-orange-800 dark:bg-orange-900/30 dark:text-orange-300' : 'bg-emerald-50 text-emerald-800 dark:bg-emerald-900/30 dark:text-emerald-300'">
              {{ platformNames[group.platform] }}
            </span>
            <span class="text-xs text-gray-500 dark:text-gray-400">#{{ group.id }} · {{ label('models', { n: group.rows.length }) }}</span>
            <span class="flex flex-wrap gap-3 border-l pl-3 text-xs dark:border-dark-600">
              <template v-for="status in statuses" :key="status">
                <span v-if="group.counts[status]" class="flex items-center gap-1" :class="'fp-' + status">
                  <i class="h-1.5 w-1.5 rounded-full bg-[var(--fp-bar)]" />{{ label(status) }} {{ group.counts[status] }}
                </span>
              </template>
            </span>
          </button>
          <div v-if="group.available" class="ml-auto flex items-center gap-3 text-xs">
            <button class="fp-link flex items-center gap-1" :disabled="disabled" @click="editor = { accountId: group.id }">
              <Icon name="plus" size="xs" />{{ label('addModel') }}
            </button>
            <button class="btn btn-secondary btn-sm" :disabled="disabled || running" @click="batch = group">
              <Icon name="play" size="xs" />{{ label('runAll') }}
            </button>
          </div>
        </header>
        <div v-if="isOpen(group.id)">
          <div class="fp-grid fp-head border-t border-gray-100 bg-gray-50 py-2.5 text-xs text-gray-500 dark:border-dark-700 dark:bg-dark-900/50 dark:text-gray-400">
            <span>{{ label('model') }}</span><span>{{ label('verdict') }}</span><span>{{ label('match') }}</span>
            <span>{{ label('trend') }} →</span><span>{{ label('plans') }}</span><span class="text-right">{{ t('common.actions') }}</span>
          </div>
          <FingerprintModelRow v-for="row in group.rows" :key="row.model" :row="row" :available="group.available" :disabled="disabled" :running="running" :timezone="state.timezone"
            @add="editor = { accountId: group.id, initial: $event }" @edit="editor = { accountId: group.id, plan: $event }"
            @toggle="toggle" @remove="deletingPlan = $event" @run="runOne"
            @delete-model="deletingModel = { accountId: group.id, accountName: group.name, model: row.model }" />
        </div>
      </section>
      <footer class="space-y-2 text-xs leading-5 text-gray-500 dark:text-gray-400">
        <div class="flex flex-wrap gap-x-4">
          <span v-for="status in ['normal', 'review', 'suspected', 'failed']" :key="status" class="flex items-center gap-1.5" :class="'fp-' + status">
            <i class="h-2 w-2 rounded-full bg-[var(--fp-bar)]" />{{ label(status) }}
          </span>
          <span>{{ label('newest') }}</span>
          <span v-if="state.timezone" class="ml-auto flex items-center gap-1"><Icon name="clock" size="xs" />{{ state.timezone }}</span>
        </div>
        <p>{{ label('note') }} {{ label('keep') }}</p>
      </footer>
      <FingerprintPlans v-if="editor" v-bind="editor" :targets="visibleTargets" :plans="state.plans" :timezone="state.timezone"
        :disabled="disabled || (!!editor.manual && running)" @close="editor = null" @changed="saved" />
      <ConfirmDialog v-if="deletingPlan" show danger :title="label('deletePlan')" :message="label('confirmDelete', { account: deletingPlan.account_name, model: deletingPlan.model })" @cancel="deletingPlan = null" @confirm="removePlan" />
      <ConfirmDialog v-if="deletingModel" show danger :title="label('deleteModel')" :message="label('confirmDeleteModel')"
        :confirm-text="t('modelIdentification.confirmDelete')" @cancel="deletingModel = null" @confirm="removeModel">
        <div class="space-y-1 break-all rounded-lg bg-gray-50 p-3 text-sm dark:bg-dark-900">
          <p>{{ deletingModel.accountName }} · #{{ deletingModel.accountId }}</p>
          <strong class="font-mono">{{ deletingModel.model }}</strong>
        </div>
      </ConfirmDialog>
      <ConfirmDialog v-if="batch" show :title="label('runAll')" :message="label('confirmAll', { name: batch.name, n: batch.rows.length }) + ' ' + label('cost', { n: batch.rows.length * 3 })" @cancel="batch = null" @confirm="runAll">
        <p class="break-all font-mono text-xs">{{ batch.rows.map(row => row.model).join(' · ') }}</p>
        <p v-if="batch.rows.length > 50" class="text-red-600">{{ label('limit') }}</p>
      </ConfirmDialog>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import FingerprintPlans from '@/components/admin/FingerprintPlans.vue'
import FingerprintModelRow from '@/components/admin/FingerprintModelRow.vue'
import { groupFingerprints, platformNames, statuses, type FingerprintRow, type FingerprintGroup } from '@/components/admin/fingerprintGroups'
import Icon from '@/components/icons/Icon.vue'
import { fingerprints, type FingerprintModel, type FingerprintPlan, type FingerprintState, type FingerprintTarget } from '@/api/admin/modelFingerprints'

const { t } = useI18n()
const label = (key: string, params = {}) => t('modelIdentification.fingerprint.' + key, params)
const targets = ref<FingerprintTarget[]>([])
const platforms = ['all', 'openai', 'anthropic'] as const
const platform = ref<typeof platforms[number]>('all')
const matchesPlatform = (item: Pick<FingerprintTarget, 'platform'>) => platform.value === 'all' || item.platform === platform.value
const visibleTargets = computed(() => targets.value.filter(matchesPlatform))
const state = ref<FingerprintState>({ history: [], current: null, unsaved: false, plans: [], timezone: '' })
const groups = computed(() => groupFingerprints(state.value, targets.value).filter(matchesPlatform))
const total = computed(() => groups.value.reduce((sum, group) => sum + group.rows.length, 0))
const expanded = ref<Record<number, boolean>>({})
const editor = ref<{ accountId: number; initial?: FingerprintModel; plan?: FingerprintPlan; manual?: boolean } | null>(null)
const deletingPlan = ref<FingerprintPlan | null>(null)
const deletingModel = ref<{ accountId: number; accountName: string; model: string } | null>(null)
const batch = ref<FingerprintGroup | null>(null)
const error = ref('')
const loading = ref(false)
const busy = ref(false)
const disabled = computed(() => loading.value || busy.value)
const running = computed(() => !!state.value.current || state.value.unsaved || state.value.plans.some(plan => plan.running))
const isOpen = (id: number) => expanded.value[id] ?? false
const modelInput = ({ model, expected }: FingerprintModel) => ({ model, expected })
let timer: ReturnType<typeof setTimeout> | undefined
let disposed = false
let generation = 0

watch(groups, visible => {
  if (visible.length && !visible.some(group => group.id in expanded.value)) expanded.value[visible[0].id] = true
})

async function updateState() {
  clearTimeout(timer)
  const request = ++generation
  try {
    const result = await fingerprints.state()
    if (request !== generation) return
    state.value = result
    if (error.value === 'failedLoad' && targets.value.length) error.value = ''
  } catch {
    if (request === generation) error.value = 'failedLoad'
  } finally {
    if (!disposed && request === generation) {
      if (running.value || error.value === 'failedLoad') timer = setTimeout(updateState, 3000)
      else if (state.value.plans.some(plan => plan.enabled)) timer = setTimeout(updateState, 15000)
    }
  }
}

async function load() {
  loading.value = true
  error.value = ''
  try {
    targets.value = await fingerprints.targets()
  } catch {
    targets.value = []
    error.value = 'failedLoad'
  } finally {
    await updateState()
    loading.value = false
  }
}

async function saved(account: number) {
  editor.value = null
  expanded.value[account] = true
  error.value = ''
  await updateState()
}

async function perform(action: () => Promise<unknown>, failure: string) {
  if (disabled.value) return
  busy.value = true
  error.value = ''
  try {
    await action()
  } catch {
    error.value = failure
  } finally {
    await updateState()
    busy.value = false
  }
}

function runOne(row: FingerprintRow) {
  if (running.value) return
  const id = row.plan?.id
  return perform(() => id ? fingerprints.runPlan(id) : fingerprints.start(row.accountId, [modelInput(row)]), 'failedStart')
}

function runAll() {
  const group = batch.value
  batch.value = null
  if (!group || running.value) return
  if (group.rows.length > 50) {
    error.value = 'limit'
    return
  }
  expanded.value[group.id] = true
  return perform(() => fingerprints.start(group.id, group.rows.map(modelInput)), 'failedStart')
}

function cancel() {
  const id = state.value.current?.id
  if (id) return perform(() => fingerprints.cancel(id), 'failedStop')
}

function toggle(plan: FingerprintPlan, enabled: boolean) {
  const { account_id, model, expected, cron_expression } = plan
  return perform(() => fingerprints.updatePlan(plan.id, { account_id, model, expected, cron_expression, enabled }), 'planFailed')
}

function removePlan() {
  const id = deletingPlan.value?.id
  deletingPlan.value = null
  if (id) return perform(() => fingerprints.deletePlan(id), 'deleteFailed')
}

function removeModel() {
  const target = deletingModel.value
  deletingModel.value = null
  if (!target) return
  const { accountId, model } = target
  return perform(async () => {
    await fingerprints.deleteModel(accountId, model)
    const keep = (item: { account_id: number; model: string }) => item.account_id !== accountId || item.model !== model
    state.value.plans = state.value.plans.filter(keep)
    state.value.history = state.value.history.filter(keep)
  }, 'deleteFailed')
}

onMounted(load)
onBeforeUnmount(() => {
  disposed = true
  clearTimeout(timer)
})
</script>

<style>
.fp-page { container-type: inline-size; }
.fp-page .fp-grid {
  display: grid;
  grid-template-columns: 1.35fr 0.95fr 1.85fr 1.1fr 1.15fr minmax(8.5rem, 0.9fr);
  align-items: center;
  gap: 0.85rem;
  padding-inline: 1.1rem;
}
.fp-page .fp-grid > * { min-width: 0; }
.fp-page .fp-link { @apply font-medium text-primary-600 hover:underline disabled:opacity-50 dark:text-primary-400; }
.fp-page .fp-normal { --fp-bar: #39bea0; @apply text-emerald-700 dark:text-emerald-400; }
.fp-page .fp-review { --fp-bar: #f9b64e; @apply text-amber-700 dark:text-amber-400; }
.fp-page .fp-suspected { --fp-bar: #f66677; @apply text-red-600 dark:text-red-400; }
.fp-page .fp-failed { --fp-bar: #64748b; @apply text-slate-600 dark:text-slate-300; }
.fp-page .fp-running { --fp-bar: #4595ed; @apply text-primary-600 dark:text-primary-400; }
.fp-page .fp-cancelled, .fp-page .fp-pending { --fp-bar: #b5bfce; @apply text-gray-500 dark:text-gray-400; }
.fp-page .fp-result { --fp-tint: color-mix(in srgb, currentColor 9%, transparent); }
@container (max-width: 850px) {
  .fp-page .fp-head { display: none; }
  .fp-page .fp-result { grid-template-columns: minmax(0, 1fr) minmax(0, 1fr); gap: 0.75rem; }
  .fp-page .fp-result > :nth-child(2) { justify-self: end; }
}
@container (max-width: 460px) {
  .fp-page .fp-result { padding-inline: 0.8rem; }
  .fp-page .fp-match, .fp-page .fp-result > :nth-child(4) { grid-column: 1 / -1; }
}
</style>
