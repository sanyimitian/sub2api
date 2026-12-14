<script setup lang="ts">
import { onBeforeUnmount } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { startSiteRegionGate } from '@/composables/siteRegionGate'
import RegionAccessBlocked from './RegionAccessBlocked.vue'

const props = defineProps<{ gate?: ReturnType<typeof startSiteRegionGate> }>()
const router = useRouter()
const { t } = useI18n()
const { pending, checking, reason, check, dispose } = props.gate ?? startSiteRegionGate()
const removeRouteHook = router.afterEach(() => { void check() })

onBeforeUnmount(() => {
  removeRouteHook()
  dispose()
})
</script>

<template>
  <main v-if="pending" class="flex min-h-screen items-center justify-center bg-gray-50 p-6 dark:bg-dark-950" aria-busy="true">
    <p role="status" class="text-sm text-gray-600 dark:text-gray-400">{{ t('regionAccess.sitePending') }}</p>
  </main>
  <RegionAccessBlocked v-else-if="reason" :reason="reason" :retrying="checking" site-wide @retry="check" />
  <slot v-else />
</template>
