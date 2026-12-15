import { ref, shallowRef, watch } from 'vue'
import { apiClient } from '@/api/client'
import { useAuthStore } from '@/stores/auth'

export const modes = ['standard', 'enhanced'] as const
export type Mode = typeof modes[number]
export interface KeyPolicy {
  id: number
  name: string
  mode: Mode
  version: number
  image_ocr?: boolean
}
interface Policies {
  keys: KeyPolicy[]
  enhanced_available: boolean
  image_ocr_available?: boolean
}

function parsePolicies(data: Policies) {
  if (!Array.isArray(data?.keys) || typeof data.enhanced_available !== 'boolean') return
  const byId = new Map<number, KeyPolicy>()
  for (const key of data.keys) {
    if (!key || !Number.isSafeInteger(key.id) || key.id <= 0 || byId.has(key.id) ||
        typeof key.name !== 'string' || !modes.includes(key.mode) ||
        !Number.isSafeInteger(key.version) || key.version < 0 ||
        (key.mode === 'enhanced' && key.version === 0)) return
    byId.set(key.id, { ...key, image_ocr: typeof key.image_ocr === 'boolean' ? key.image_ocr : undefined })
  }
  return { byId, enhancedAvailable: data.enhanced_available, imageOcrAvailable: data.image_ocr_available === true }
}

function accountChanged(event: StorageEvent, userId: number) {
  if (event.key === null || (event.key === 'auth_token' && !event.newValue)) return true
  if (event.key !== 'auth_user') return false
  try {
    return JSON.parse(event.newValue ?? 'null')?.id !== userId
  } catch {
    return true
  }
}

// Keep each view's snapshot local. Account changes and unmounts invalidate pending reads and saves.
export function useKeyPolicies() {
  const auth = useAuthStore()
  const session = shallowRef<AbortSignal>()
  const policies = shallowRef<ReturnType<typeof parsePolicies>>()
  const policyLoading = ref(false)
  let revision = 0

  watch(() => auth.isAuthenticated ? auth.user?.id : undefined, (userId, _, onCleanup) => {
    policies.value = undefined
    policyLoading.value = false
    if (!userId) {
      session.value = undefined
      return
    }
    const controller = new AbortController()
    // Another tab can replace the API client's stored login before Pinia updates in this tab.
    window.addEventListener('storage', event => {
      if (!accountChanged(event, userId)) return
      controller.abort()
      policies.value = undefined
      policyLoading.value = false
      session.value = undefined
    }, { signal: controller.signal })
    onCleanup(() => controller.abort())
    session.value = controller.signal
  }, { immediate: true, flush: 'sync' })

  async function refreshPolicies() {
    const signal = session.value
    if (!signal || signal.aborted) return
    const request = ++revision
    policyLoading.value = true
    let result
    try {
      const { data } = await apiClient.get<Policies>('/privacy/policies', { signal })
      result = parsePolicies(data)
    } catch {
      result = undefined
    }
    if (signal.aborted || request !== revision) return
    policies.value = result
    policyLoading.value = false
  }

  return { session, policies, policyLoading, refreshPolicies }
}
