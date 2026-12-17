<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { getRecipientSuggestions } from '@/api/mail'
import type { RecipientSuggestion } from '@/api/types'

const props = withDefaults(
  defineProps<{
    modelValue: string
    placeholder?: string
    ariaLabel?: string
    /** 另一个地址输入框的值（收件人/抄送互相过滤）。 */
    exclude?: string
    inputClass?: string
    /** 下拉列表挂到 body 并固定定位，避免被弹窗滚动容器裁剪。 */
    teleportDropdown?: boolean
  }>(),
  {
    placeholder: '',
    ariaLabel: '',
    exclude: '',
    inputClass: '',
    teleportDropdown: false,
  },
)

const emit = defineEmits<{
  'update:modelValue': [value: string]
}>()

const { t } = useI18n()
const inputEl = ref<HTMLInputElement | null>(null)
const suggestions = ref<RecipientSuggestion[]>([])
const open = ref(false)
const activeIndex = ref(-1)
const listboxId = `recipient-suggestions-${useId()}`
const dropdownStyle = ref<Record<string, string>>({})

const defaultInputClass =
  'w-full border-0 bg-transparent px-4 pb-3 text-sm outline-none placeholder:text-content-3 sm:py-3 sm:pl-0'
const resolvedInputClass = computed(() => props.inputClass || defaultInputClass)

let debounceTimer: ReturnType<typeof setTimeout> | undefined
let blurTimer: ReturnType<typeof setTimeout> | undefined
let requestSeq = 0
let suppressFocusOpen = false

function lastSeparatorIndex(value: string): number {
  return Math.max(value.lastIndexOf(','), value.lastIndexOf(';'))
}

function currentToken(): string {
  const value = props.modelValue
  return value.slice(lastSeparatorIndex(value) + 1)
}

/** 已完整输入的地址（含另一个字段），用于从建议中过滤。 */
function enteredAddresses(): Set<string> {
  const result = new Set<string>()
  for (const value of [props.modelValue, props.exclude]) {
    for (const part of value.split(/[,;]/)) {
      const address = part.trim().toLowerCase()
      if (address.includes('@')) {
        result.add(address)
      }
    }
  }
  return result
}

function matchesToken(item: RecipientSuggestion, token: string): boolean {
  if (!token) return true
  return (
    item.email.toLowerCase().includes(token) ||
    (item.name || '').toLowerCase().includes(token)
  )
}

function scheduleLoad(immediate = false) {
  if (debounceTimer) {
    clearTimeout(debounceTimer)
    debounceTimer = undefined
  }
  if (immediate) {
    void load()
    return
  }
  debounceTimer = setTimeout(() => {
    debounceTimer = undefined
    void load()
  }, 180)
}

async function load() {
  const token = currentToken().trim()
  const seq = ++requestSeq
  try {
    const response = await getRecipientSuggestions(token)
    if (seq !== requestSeq || document.activeElement !== inputEl.value) {
      return
    }
    const entered = enteredAddresses()
    suggestions.value = response.items.filter(
      (item) => !entered.has(item.email.trim().toLowerCase()),
    )
    activeIndex.value = token && suggestions.value.length ? 0 : -1
    open.value = suggestions.value.length > 0
  } catch {
    if (seq !== requestSeq) {
      return
    }
    suggestions.value = []
    activeIndex.value = -1
    open.value = false
  }
}

function onInput(event: Event) {
  const value = (event.target as HTMLInputElement).value
  emit('update:modelValue', value)
  // 立即用新片段过滤已有建议，避免旧结果在选择时仍可被 Tab 接受。
  const token = value.slice(lastSeparatorIndex(value) + 1).trim().toLowerCase()
  suggestions.value = suggestions.value.filter((item) => matchesToken(item, token))
  activeIndex.value = -1
  open.value = suggestions.value.length > 0
  scheduleLoad()
}

function onFocus() {
  if (blurTimer) {
    clearTimeout(blurTimer)
    blurTimer = undefined
  }
  if (suppressFocusOpen) {
    suppressFocusOpen = false
    return
  }
  scheduleLoad(true)
}

function onBlur() {
  if (blurTimer) {
    clearTimeout(blurTimer)
  }
  blurTimer = setTimeout(() => {
    blurTimer = undefined
    open.value = false
    activeIndex.value = -1
  }, 120)
}

function optionId(index: number): string {
  return `${listboxId}-option-${index}`
}

function updateDropdownPosition() {
  if (!props.teleportDropdown || !inputEl.value) {
    return
  }
  const rect = inputEl.value.getBoundingClientRect()
  dropdownStyle.value = {
    top: `${rect.bottom + 4}px`,
    left: `${rect.left}px`,
    width: `${rect.width}px`,
  }
}

watch(open, (isOpen) => {
  if (isOpen) {
    updateDropdownPosition()
    void nextTick(updateDropdownPosition)
  }
})

async function scrollActiveIntoView() {
  await nextTick()
  if (activeIndex.value < 0) {
    return
  }
  document.getElementById(optionId(activeIndex.value))?.scrollIntoView({ block: 'nearest' })
}

function choose(item: RecipientSuggestion) {
  const value = props.modelValue
  const separator = lastSeparatorIndex(value)
  const prefix = value.slice(0, separator + 1)
  const token = value.slice(separator + 1)
  const leading = token.match(/^\s*/)?.[0] ?? ''
  emit('update:modelValue', `${prefix}${leading}${item.email}, `)
  suggestions.value = []
  activeIndex.value = -1
  open.value = false
  if (document.activeElement !== inputEl.value) {
    suppressFocusOpen = true
    inputEl.value?.focus()
    suppressFocusOpen = false
  }
}

function onKeydown(event: KeyboardEvent) {
  if (event.isComposing || event.ctrlKey || event.metaKey || event.altKey) {
    return
  }
  const hasSuggestions = open.value && suggestions.value.length > 0

  if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
    if (!hasSuggestions) {
      return
    }
    event.preventDefault()
    if (event.key === 'ArrowDown') {
      activeIndex.value = (activeIndex.value + 1) % suggestions.value.length
    } else {
      activeIndex.value =
        activeIndex.value <= 0 ? suggestions.value.length - 1 : activeIndex.value - 1
    }
    void scrollActiveIntoView()
    return
  }

  if (event.key === 'Tab') {
    // Shift+Tab 始终保留默认焦点行为；空输入且未主动选择时也不拦截，
    // 避免用户想切到下一个字段却被自动补全。
    if (event.shiftKey || !hasSuggestions) {
      return
    }
    const token = currentToken().trim()
    if (!token && activeIndex.value < 0) {
      return
    }
    const item = suggestions.value[activeIndex.value >= 0 ? activeIndex.value : 0]
    if (!item) {
      return
    }
    event.preventDefault()
    choose(item)
    return
  }

  if (event.key === 'Enter' && hasSuggestions) {
    const index =
      activeIndex.value >= 0 ? activeIndex.value : currentToken().trim() ? 0 : -1
    if (index < 0) {
      return
    }
    const item = suggestions.value[index]
    if (!item) {
      return
    }
    event.preventDefault()
    choose(item)
    return
  }

  if (event.key === 'Escape' && open.value) {
    event.stopPropagation()
    open.value = false
    activeIndex.value = -1
  }
}

// 另一个字段新增地址时，立即从当前建议中移除重复项。
watch(
  () => props.exclude,
  () => {
    const entered = enteredAddresses()
    suggestions.value = suggestions.value.filter(
      (item) => !entered.has(item.email.trim().toLowerCase()),
    )
    if (!suggestions.value.length) {
      activeIndex.value = -1
      open.value = false
    } else if (activeIndex.value >= suggestions.value.length) {
      activeIndex.value = suggestions.value.length - 1
    }
  },
)

function handleViewportChange() {
  if (open.value) {
    updateDropdownPosition()
  }
}

onMounted(() => {
  if (props.teleportDropdown) {
    window.addEventListener('resize', handleViewportChange)
    window.addEventListener('scroll', handleViewportChange, true)
  }
})

onBeforeUnmount(() => {
  if (debounceTimer) {
    clearTimeout(debounceTimer)
  }
  if (blurTimer) {
    clearTimeout(blurTimer)
  }
  if (props.teleportDropdown) {
    window.removeEventListener('resize', handleViewportChange)
    window.removeEventListener('scroll', handleViewportChange, true)
  }
})
</script>

<template>
  <div class="relative">
    <input
      ref="inputEl"
      :value="modelValue"
      type="text"
      autocomplete="off"
      spellcheck="false"
      role="combobox"
      aria-autocomplete="list"
      aria-haspopup="listbox"
      :aria-label="ariaLabel || placeholder"
      :aria-expanded="open && suggestions.length > 0"
      :aria-controls="open && suggestions.length ? listboxId : undefined"
      :aria-activedescendant="activeIndex >= 0 ? optionId(activeIndex) : undefined"
      :placeholder="placeholder"
      :class="resolvedInputClass"
      @input="onInput"
      @focus="onFocus"
      @blur="onBlur"
      @keydown="onKeydown"
    />
    <Teleport to="body" :disabled="!teleportDropdown">
      <div
        v-if="open && suggestions.length"
        :id="listboxId"
        role="listbox"
        :aria-label="t('mail.compose.recipientSuggestions')"
        class="max-h-72 overflow-y-auto rounded-xl border border-line bg-surface py-1 shadow-lg"
        :class="teleportDropdown ? 'fixed z-[90]' : 'absolute left-0 right-0 top-full z-30 mt-1'"
        :style="teleportDropdown ? dropdownStyle : undefined"
      >
        <button
          v-for="(item, index) in suggestions"
          :id="optionId(index)"
          :key="item.email"
          type="button"
          tabindex="-1"
          role="option"
          :aria-selected="index === activeIndex"
          class="flex w-full items-center gap-2 px-3 py-2 text-left text-sm transition-colors"
          :class="index === activeIndex ? 'bg-page text-content-1' : 'text-content-2 hover:bg-page'"
          @mousedown.prevent
          @mouseenter="activeIndex = index"
          @click="choose(item)"
        >
          <span class="min-w-0 flex-1">
            <span v-if="item.name && item.name !== item.email" class="block truncate font-medium">
              {{ item.name }}
            </span>
            <span class="block truncate text-xs text-content-3">{{ item.email }}</span>
          </span>
          <kbd
            v-if="index === activeIndex"
            class="shrink-0 rounded border border-line px-1.5 py-0.5 text-[10px] font-normal text-content-3"
          >
            {{ t('mail.compose.tabToComplete') }}
          </kbd>
        </button>
      </div>
    </Teleport>
  </div>
</template>
