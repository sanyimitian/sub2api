<template>
  <div class="card">
    <div class="border-b border-gray-100 px-6 py-4 dark:border-dark-700">
      <h2 class="text-lg font-medium text-gray-900 dark:text-white">
        {{ t('profile.balanceNotify.title') }}
      </h2>
      <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">
        {{ t('profile.balanceNotify.description') }}
      </p>
    </div>
    <div class="px-6 py-6 space-y-6">
      <!-- Enable toggle -->
      <div class="flex items-center justify-between">
        <label class="input-label mb-0">{{ t('profile.balanceNotify.enabled') }}</label>
        <label class="relative inline-flex items-center cursor-pointer">
          <input type="checkbox" v-model="notifyEnabled" @change="handleToggle" class="sr-only peer" />
          <div class="w-11 h-6 bg-gray-200 peer-focus:outline-none peer-focus:ring-4 peer-focus:ring-primary-300 dark:peer-focus:ring-primary-800 rounded-full peer dark:bg-gray-700 peer-checked:after:translate-x-full peer-checked:after:border-white after:content-[''] after:absolute after:top-[2px] after:left-[2px] after:bg-white after:border-gray-300 after:border after:rounded-full after:h-5 after:w-5 after:transition-all dark:after:border-gray-600 peer-checked:bg-primary-600"></div>
        </label>
      </div>

      <template v-if="notifyEnabled">
        <!-- Custom threshold with save button -->
        <div>
          <label class="input-label">
            {{ t('profile.balanceNotify.threshold') }}
            <span class="text-xs text-gray-400 ml-2">{{ t('profile.balanceNotify.thresholdHint') }}</span>
          </label>
          <div class="flex items-center gap-2">
            <span class="text-gray-500">$</span>
            <input
              v-model.number="customThreshold"
              type="number"
              min="0"
              step="0.01"
              class="input flex-1"
              :placeholder="systemDefaultThreshold > 0 ? `${t('profile.balanceNotify.systemDefault')} $${systemDefaultThreshold}` : t('profile.balanceNotify.thresholdPlaceholder')"
            />
            <button
              @click="handleThresholdUpdate"
              :disabled="savingThreshold"
              class="btn btn-primary btn-sm whitespace-nowrap"
            >
              {{ savingThreshold ? t('common.saving') : t('common.save') }}
            </button>
          </div>
        </div>

        <!-- Email list with toggles -->
        <div>
          <p v-if="primaryEmail" class="mb-2 text-sm text-gray-700 dark:text-gray-300 break-all">
            {{ t('profile.balanceNotify.primaryEmail') }}: {{ primaryEmail }}
            <span v-if="primaryEmailDisabled">（{{ t('profile.balanceNotify.primaryEmailDisabled') }}）</span>
          </p>
          <label class="input-label">{{ t('profile.balanceNotify.extraEmails') }}</label>
          <p class="mb-2 text-xs text-gray-600 dark:text-gray-300">
            {{ t(primaryEmail
              ? primaryEmailDisabled ? 'profile.balanceNotify.primaryEmailDisabledHint' : 'profile.balanceNotify.extraEmailsHint'
              : 'profile.balanceNotify.noPrimaryEmailHint') }}
          </p>

          <!-- Saved email entries -->
          <div v-if="emailEntries.length > 0" class="space-y-2 mb-3">
            <div v-for="(entry, idx) in emailEntries" :key="idx"
              class="flex items-center justify-between px-3 py-2 bg-gray-50 dark:bg-dark-700 rounded-lg">
              <div class="flex items-center gap-2 min-w-0 flex-1">
                <label class="relative inline-flex items-center cursor-pointer shrink-0">
                  <input type="checkbox" :checked="!entry.disabled" @change="handleEmailToggle(entry)" class="sr-only peer" />
                  <div class="w-9 h-5 bg-gray-200 peer-focus:outline-none rounded-full peer dark:bg-gray-600 peer-checked:after:translate-x-full peer-checked:after:border-white after:content-[''] after:absolute after:top-[2px] after:left-[2px] after:bg-white after:border-gray-300 after:border after:rounded-full after:h-4 after:w-4 after:transition-all dark:after:border-gray-500 peer-checked:bg-primary-600"></div>
                </label>
                <span class="text-sm text-gray-700 dark:text-gray-300 truncate">{{ entry.email }}</span>
              </div>
              <div class="flex items-center gap-2 shrink-0">
                <template v-if="!entry.verified">
                  <!-- Inline verify flow for saved unverified emails -->
                  <template v-if="verifyingEmail === entry.email">
                    <input
                      v-model="verifyCode"
                      type="text"
                      maxlength="6"
                      class="w-20 rounded border border-gray-300 px-2 py-1 text-xs dark:border-dark-500 dark:bg-dark-700"
                      :placeholder="t('profile.balanceNotify.codePlaceholder')"
                    />
                    <button @click="verifySavedEmail(entry.email)" :disabled="!verifyCode || verifyCode.length !== 6 || verifyingSaved" class="text-xs text-primary-600 hover:text-primary-700">
                      {{ t('profile.balanceNotify.verify') }}
                    </button>
                    <span v-if="verifyCountdown > 0" class="text-xs text-gray-400">{{ verifyCountdown }}s</span>
                    <button v-else @click="sendCodeForSaved(entry.email)" :disabled="sendingSavedCode" class="text-xs text-gray-500 hover:text-gray-700">
                      {{ t('profile.balanceNotify.resend') }}
                    </button>
                    <button @click="verifyingEmail = ''" class="text-xs text-gray-400 hover:text-gray-600">
                      {{ t('common.cancel') }}
                    </button>
                  </template>
                  <template v-else>
                    <button @click="sendCodeForSaved(entry.email)" :disabled="sendingSavedCode" class="text-xs text-primary-600 hover:text-primary-700">
                      {{ t('profile.balanceNotify.verify') }}
                    </button>
                    <span class="text-xs text-yellow-500">{{ t('profile.balanceNotify.unverified') }}</span>
                  </template>
                </template>
                <span v-else class="text-xs text-green-500">{{ t('profile.balanceNotify.verified') }}</span>
                <button @click="handleRemoveEmail(entry.email)" class="text-red-500 hover:text-red-700 text-xs">
                  {{ t('profile.balanceNotify.removeEmail') }}
                </button>
              </div>
            </div>
          </div>

          <!-- Pending (unverified) emails in verification flow -->
          <div v-if="pendingEmails.length > 0" class="space-y-2 mb-3">
            <div v-for="pe in pendingEmails" :key="pe.email"
              class="space-y-2 px-3 py-3 bg-yellow-50 dark:bg-yellow-900/10 rounded-lg border border-yellow-200 dark:border-yellow-800">
              <div class="flex items-center gap-2">
                <span class="min-w-0 flex-1 break-all text-sm text-gray-700 dark:text-gray-300">{{ pe.email }}</span>
                <button @click="removePending(pe)" :disabled="pe.verifying" class="shrink-0 text-xs text-red-500 hover:text-red-700">
                  {{ t('profile.balanceNotify.removeEmail') }}
                </button>
              </div>
              <div class="flex flex-wrap items-center gap-2">
                <input
                  v-focus
                  v-model="pe.code"
                  :readonly="pe.verifying"
                  type="text"
                  inputmode="numeric"
                  autocomplete="one-time-code"
                  maxlength="6"
                  class="input min-w-0 basis-32 grow sm:max-w-48"
                  :aria-label="t('profile.balanceNotify.enterCode') + ' (' + pe.email + ')'"
                  :placeholder="t('profile.balanceNotify.codePlaceholder')"
                  @keydown.enter.prevent="verifyPending(pe)"
                />
                <button @click="verifyPending(pe)" :disabled="!canVerify(pe)" class="btn btn-primary btn-sm">
                  {{ t(pe.verifying ? 'common.verifying' : 'profile.balanceNotify.verify') }}
                </button>
                <span v-if="pe.countdown > 0" class="text-xs text-gray-500 dark:text-gray-400">{{ t('profile.balanceNotify.resend') }} ({{ pe.countdown }}s)</span>
                <button v-else @click="sendCodeFor(pe)" :disabled="pe.sending || pe.verifying" class="text-sm text-primary-600 hover:text-primary-700 dark:text-primary-400">
                  {{ t(pe.sending ? 'common.sending' : 'profile.balanceNotify.resend') }}
                </button>
              </div>
            </div>
          </div>

          <!-- Add new email input (hidden when at limit) -->
          <div v-if="canAddMore" class="flex flex-col gap-2 sm:flex-row">
            <input
              ref="emailInput"
              v-model="newEmail"
              type="email"
              class="input min-w-0 sm:flex-1"
              :placeholder="t('profile.balanceNotify.emailPlaceholder')"
              @keydown.enter.prevent="addPendingEmail"
            />
            <button
              @click="addPendingEmail"
              :disabled="!newEmail.trim()"
              class="btn btn-secondary whitespace-nowrap"
            >
              {{ t('profile.balanceNotify.sendCode') }}
            </button>
          </div>
          <p v-else class="text-xs text-gray-400">
            {{ t('profile.balanceNotify.maxEmailsReached') }}
          </p>
        </div>
      </template>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, reactive, computed, watch, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '@/stores/auth'
import { useAppStore } from '@/stores/app'
import { userAPI } from '@/api'
import { extractApiErrorMessage } from '@/utils/apiError'
import type { NotifyEmailEntry, User } from '@/types'

const maxTotalEmails = 3

interface PendingEmail {
  email: string
  code: string
  sending: boolean
  verifying: boolean
  countdown: number
  timer: ReturnType<typeof setInterval> | null
}

const props = defineProps<{
  enabled: boolean
  threshold: number | null
  extraEmails: NotifyEmailEntry[]
  systemDefaultThreshold: number
  userEmail: string
}>()

const { t } = useI18n()
const authStore = useAuthStore()
const appStore = useAppStore()

const notifyEnabled = ref(props.enabled)
const primaryEmail = computed(() => {
  const email = props.userEmail.trim()
  return /@(linuxdo|oidc|wechat|dingtalk)-connect\.invalid$/i.test(email) ? '' : email
})
const customThreshold = ref<number | null>(props.threshold)
const emailEntries = ref<NotifyEmailEntry[]>([...props.extraEmails])
const primaryEmailDisabled = computed(() => Boolean(primaryEmail.value) && emailEntries.value.some(
  entry => entry.disabled && entry.email.trim().toLowerCase() === primaryEmail.value.toLowerCase()
))
const pendingEmails = ref<PendingEmail[]>([])
const emailInput = ref<HTMLInputElement | null>(null)
const vFocus = { mounted: (el: HTMLInputElement) => el.focus() }
const newEmail = ref('')
const savingThreshold = ref(false)

// State for verifying saved unverified emails
const verifyingEmail = ref('')
const verifyCode = ref('')
const verifyingSaved = ref(false)
const sendingSavedCode = ref(false)
const verifyCountdown = ref(0)
let verifyTimer: ReturnType<typeof setInterval> | null = null
let disposed = false

const canAddMore = computed(() => {
  return emailEntries.value.length + pendingEmails.value.length < maxTotalEmails
})

watch(() => props.enabled, (val) => { notifyEnabled.value = val })
watch(() => props.threshold, (val) => { customThreshold.value = val })
watch(() => props.extraEmails, (val) => { emailEntries.value = [...val] })

onUnmounted(() => {
  disposed = true
  for (const pe of pendingEmails.value) {
    if (pe.timer) clearInterval(pe.timer)
  }
  if (verifyTimer) clearInterval(verifyTimer)
})

const handleToggle = async () => {
  try {
    const updated = await userAPI.updateProfile({ balance_notify_enabled: notifyEnabled.value })
    authStore.user = updated
  } catch (err: unknown) {
    appStore.showError(extractApiErrorMessage(err, t('common.error')))
    notifyEnabled.value = !notifyEnabled.value
  }
}

const handleThresholdUpdate = async () => {
  savingThreshold.value = true
  try {
    const threshold = customThreshold.value && customThreshold.value > 0 ? customThreshold.value : 0
    const updated = await userAPI.updateProfile({ balance_notify_threshold: threshold })
    authStore.user = updated
    appStore.showSuccess(t('common.saved'))
  } catch (err: unknown) {
    appStore.showError(extractApiErrorMessage(err, t('common.error')))
  } finally {
    savingThreshold.value = false
  }
}

// The server reads and replaces the whole address list on each write.
// Serialize changes from this card, including writes for different addresses.
let emailWrites: Promise<unknown> = Promise.resolve()
function updateEmailEntries(save: () => Promise<User>) {
  const userId = authStore.user?.id
  const request = emailWrites.then(async () => {
    if (disposed || !userId || authStore.user?.id !== userId) return false
    try {
      const updated = await save()
      if (disposed || updated.id !== userId || authStore.user?.id !== userId) return false
      emailEntries.value = [...(updated.balance_notify_extra_emails ?? [])]
      authStore.user.balance_notify_extra_emails = emailEntries.value
      return true
    } catch (err: unknown) {
      if (!disposed) appStore.showError(extractApiErrorMessage(err, t('common.error')))
      return false
    }
  })
  emailWrites = request
  return request
}

function handleEmailToggle(entry: NotifyEmailEntry) {
  return updateEmailEntries(() => userAPI.toggleNotifyEmail(entry.email, !entry.disabled))
}

function addPendingEmail() {
  const email = newEmail.value.trim()
  if (!email || !canAddMore.value) return
  if (!emailInput.value?.checkValidity() || !/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email)) {
    appStore.showError(t('common.invalidEmail'))
    return
  }
  // Check duplicates
  const isDuplicate = primaryEmail.value.toLowerCase() === email.toLowerCase()
    || emailEntries.value.some(e => e.email.trim().toLowerCase() === email.toLowerCase())
    || pendingEmails.value.some(p => p.email.trim().toLowerCase() === email.toLowerCase())
  if (isDuplicate) {
    appStore.showError(t('profile.balanceNotify.emailDuplicate'))
    return
  }
  const pending = reactive<PendingEmail>({ email, code: '', sending: false, verifying: false, countdown: 0, timer: null })
  pendingEmails.value.push(pending)
  newEmail.value = ''
  void sendCodeFor(pending)
}

function removePending(pe: PendingEmail) {
  if (pe.timer) clearInterval(pe.timer)
  pendingEmails.value = pendingEmails.value.filter(entry => entry !== pe)
}

async function sendCodeFor(pe: PendingEmail) {
  if (pe.sending || pe.verifying || pe.countdown > 0) return
  const previousCode = pe.code
  pe.sending = true
  try {
    await userAPI.sendNotifyEmailCode(pe.email)
    if (disposed || !pendingEmails.value.includes(pe)) return
    // A successful resend replaces the old code. Keep any input typed while waiting.
    if (pe.code === previousCode) pe.code = ''
    pe.countdown = 60
    pe.timer = setInterval(() => {
      pe.countdown--
      if (pe.countdown <= 0 && pe.timer) {
        clearInterval(pe.timer)
        pe.timer = null
      }
    }, 1000)
    appStore.showSuccess(t('profile.balanceNotify.codeSent'))
  } catch (err: unknown) {
    if (disposed || !pendingEmails.value.includes(pe)) return
    appStore.showError(extractApiErrorMessage(err, t('common.error')))
  } finally {
    pe.sending = false
  }
}

function canVerify(pe: PendingEmail) {
  return !pe.sending && !pe.verifying && /^\d{6}$/.test(pe.code)
}

function verifyEmail(email: string, code: string) {
  return updateEmailEntries(() => userAPI.verifyNotifyEmail(email, code))
}

async function verifyPending(pe: PendingEmail) {
  if (!canVerify(pe)) return
  pe.verifying = true
  if (await verifyEmail(pe.email, pe.code)) {
    removePending(pe)
    appStore.showSuccess(t('profile.balanceNotify.verifySuccess'))
  }
  pe.verifying = false
}

const handleRemoveEmail = async (email: string) => {
  if (await updateEmailEntries(() => userAPI.removeNotifyEmail(email))) {
    appStore.showSuccess(t('profile.balanceNotify.removeSuccess'))
  }
}

// Verify saved unverified emails
async function sendCodeForSaved(email: string) {
  sendingSavedCode.value = true
  try {
    await userAPI.sendNotifyEmailCode(email)
    if (disposed) return
    verifyingEmail.value = email
    verifyCode.value = ''
    verifyCountdown.value = 60
    if (verifyTimer) clearInterval(verifyTimer)
    verifyTimer = setInterval(() => {
      verifyCountdown.value--
      if (verifyCountdown.value <= 0 && verifyTimer) {
        clearInterval(verifyTimer)
        verifyTimer = null
      }
    }, 1000)
    appStore.showSuccess(t('profile.balanceNotify.codeSent'))
  } catch (err: unknown) {
    appStore.showError(extractApiErrorMessage(err, t('common.error')))
  } finally {
    sendingSavedCode.value = false
  }
}

async function verifySavedEmail(email: string) {
  if (!verifyCode.value || verifyCode.value.length !== 6) return
  verifyingSaved.value = true
  if (await verifyEmail(email, verifyCode.value)) {
    verifyingEmail.value = ''
    verifyCode.value = ''
    if (verifyTimer) { clearInterval(verifyTimer); verifyTimer = null }
    appStore.showSuccess(t('profile.balanceNotify.verifySuccess'))
  }
  verifyingSaved.value = false
}
</script>
