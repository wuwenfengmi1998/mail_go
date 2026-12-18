import { nextTick, onBeforeUnmount, onMounted, watch, type Ref } from 'vue'
import { useAuthStore } from '@/stores/auth'
import { useMailScrollStore } from '@/stores/mailScroll'

const MAX_RESTORE_FRAMES = 12

// 按列表上下文记录窗口滚动位置：key 变化或加载期间不写入，
// 数据渲染完成后再恢复，避免骨架屏高度不足时位置被重置为 0。
export function useListScrollRestore(key: Ref<string>, ready: Ref<boolean>) {
  const auth = useAuthStore()
  const scroll = useMailScrollStore()

  let mounted = false
  let activeKey = key.value
  let tracking = false
  let restoring = false
  let scrollFrame: number | undefined
  let restoreFrame: number | undefined
  let restoreToken = 0
  let pendingSaveKey: string | null = null

  function flushSave() {
    if (scrollFrame !== undefined) {
      cancelAnimationFrame(scrollFrame)
      scrollFrame = undefined
    }
    const keyToSave = pendingSaveKey ?? activeKey
    pendingSaveKey = null
    if (tracking && !restoring && keyToSave && auth.isAuthenticated) {
      scroll.set(keyToSave, window.scrollY)
    }
  }

  function cancelRestore(resumeTracking = false) {
    restoreToken += 1
    if (restoreFrame !== undefined) {
      cancelAnimationFrame(restoreFrame)
      restoreFrame = undefined
    }
    restoring = false
    if (resumeTracking) {
      tracking = ready.value && key.value === activeKey
    }
  }

  function onScroll() {
    if (!tracking || restoring) {
      return
    }
    pendingSaveKey = activeKey
    if (scrollFrame !== undefined) {
      return
    }
    scrollFrame = requestAnimationFrame(() => {
      scrollFrame = undefined
      const keyToSave = pendingSaveKey
      pendingSaveKey = null
      if (
        !keyToSave ||
        !tracking ||
        restoring ||
        !auth.isAuthenticated ||
        keyToSave !== activeKey ||
        !ready.value ||
        key.value !== activeKey
      ) {
        return
      }
      scroll.set(keyToSave, window.scrollY)
    })
  }

  function onUserInteract() {
    if (!restoring) {
      return
    }
    // 用户主动滚动时立即交还控制权，不再继续程序化恢复
    cancelRestore(true)
  }

  function finishRestore(token: number, targetKey: string) {
    if (token !== restoreToken) {
      return
    }
    restoring = false
    scroll.set(targetKey, window.scrollY)
    tracking = ready.value && key.value === activeKey
  }

  function restoreFrameStep(
    token: number,
    targetKey: string,
    desired: number,
    attempt: number,
  ) {
    restoreFrame = undefined
    if (token !== restoreToken || activeKey !== targetKey) {
      return
    }
    const maxY = Math.max(0, document.documentElement.scrollHeight - window.innerHeight)
    const target = Math.min(desired, maxY)
    window.scrollTo({ top: target, left: 0, behavior: 'auto' })
    const reached = Math.abs(window.scrollY - target) <= 1
    const canReachDesired = maxY >= desired - 1
    if (reached && (canReachDesired || attempt >= MAX_RESTORE_FRAMES)) {
      finishRestore(token, targetKey)
      return
    }
    if (attempt >= MAX_RESTORE_FRAMES) {
      finishRestore(token, targetKey)
      return
    }
    restoreFrame = requestAnimationFrame(() => {
      restoreFrameStep(token, targetKey, desired, attempt + 1)
    })
  }

  function startRestore() {
    if (!mounted) {
      return
    }
    const targetKey = activeKey
    const desired = scroll.get(targetKey)
    cancelRestore()
    tracking = false
    restoring = true
    const token = restoreToken
    void nextTick(() => {
      if (token !== restoreToken || activeKey !== targetKey || !mounted) {
        return
      }
      restoreFrameStep(token, targetKey, desired, 0)
    })
  }

  watch(
    key,
    (nextKey) => {
      if (nextKey === activeKey) {
        return
      }
      flushSave()
      cancelRestore()
      activeKey = nextKey
      tracking = false
    },
    { flush: 'sync' },
  )

  watch(ready, (isReady) => {
    if (!mounted) {
      return
    }
    if (!isReady) {
      flushSave()
      cancelRestore()
      tracking = false
      return
    }
    startRestore()
  })

  onMounted(() => {
    mounted = true
    window.addEventListener('scroll', onScroll, { passive: true })
    window.addEventListener('wheel', onUserInteract, { passive: true })
    window.addEventListener('touchstart', onUserInteract, { passive: true })
    if (ready.value) {
      startRestore()
    }
  })

  onBeforeUnmount(() => {
    flushSave()
    cancelRestore()
    mounted = false
    window.removeEventListener('scroll', onScroll)
    window.removeEventListener('wheel', onUserInteract)
    window.removeEventListener('touchstart', onUserInteract)
  })

  return {
    saveNow: flushSave,
  }
}
