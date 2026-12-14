<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, useId } from 'vue'
import { useI18n } from 'vue-i18n'
import { getRecipientSuggestions } from '@/api/mail'
import {
  analyzeSearchToken,
  completeSearchToken,
  contactQueryForToken,
  staticOperatorSuggestions,
  type SearchTokenContext,
} from '@/utils/searchSyntax'

interface Suggestion {
  id: string
  completedToken: string
  display: string
  description: string
  appendSpace: boolean
}

const props = withDefaults(
  defineProps<{
    modelValue: string
    placeholder?: string
    ariaLabel?: string
    size?: 'sm' | 'md'
  }>(),
  {
    placeholder: '',
    ariaLabel: '',
    size: 'md',
  },
)

const emit = defineEmits<{
  'update:modelValue': [value: string]
  input: [value: string]
  submit: []
}>()

const { t } = useI18n()
const rootRef = ref<HTMLElement | null>(null)
const inputEl = ref<HTMLInputElement | null>(null)
const suggestions = ref<Suggestion[]>([])
const open = ref(false)
const activeIndex = ref(-1)
const listboxId = `search-suggestions-${useId()}`

let activeContext: SearchTokenContext | null = null
let refreshSeq = 0
let debounceTimer: ReturnType<typeof setTimeout> | undefined
let blurTimer: ReturnType<typeof setTimeout> | undefined

const showSuggestions = computed(() => open.value && suggestions.value.length > 0)

function optionId(index: number): string {
  return `${listboxId}-option-${index}`
}

async function scrollActiveIntoView() {
  await nextTick()
  if (activeIndex.value < 0) {
    return
  }
  document.getElementById(optionId(activeIndex.value))?.scrollIntoView({ block: 'nearest' })
}

function closeSuggestions() {
  open.value = false
  activeIndex.value = -1
  suggestions.value = []
  activeContext = null
}

async function loadContacts(seq: number, context: SearchTokenContext, query: string) {
  try {
    const response = await getRecipientSuggestions(query)
    if (seq !== refreshSeq || document.activeElement !== inputEl.value) {
      return
    }
    const prefix = context.prefix
    if (!prefix) {
      return
    }
    const currentToken = context.token.toLowerCase()
    const items: Suggestion[] = []
    for (const item of response.items) {
      const email = item.email.trim()
      const full = `${prefix}:${email}`
      if (full.toLowerCase() === currentToken) {
        continue
      }
      items.push({
        id: `contact:${prefix}:${email}`,
        completedToken: full,
        display: item.name && item.name !== email ? item.name : email,
        description: item.name && item.name !== email ? email : '',
        appendSpace: true,
      })
    }
    suggestions.value = items
    activeIndex.value = suggestions.value.length ? 0 : -1
    open.value = suggestions.value.length > 0
    if (open.value) {
      activeContext = context
    }
  } catch {
    if (seq !== refreshSeq) {
      return
    }
    closeSuggestions()
  }
}

function refreshSuggestions(value: string, position: number, immediate = false) {
  if (debounceTimer) {
    clearTimeout(debounceTimer)
    debounceTimer = undefined
  }
  const seq = ++refreshSeq
  const context = analyzeSearchToken(value, position)
  const contactQuery = contactQueryForToken(context)

  if (contactQuery !== null) {
    suggestions.value = []
    activeIndex.value = -1
    open.value = false
    activeContext = null
    const run = () => {
      debounceTimer = undefined
      if (seq !== refreshSeq) {
        return
      }
      void loadContacts(seq, context, contactQuery)
    }
    if (immediate) {
      run()
    } else {
      debounceTimer = setTimeout(run, 180)
    }
    return
  }

  const defs = staticOperatorSuggestions(context)
  suggestions.value = defs.map((def) => ({
    id: `operator:${def.token}`,
    completedToken: def.token,
    display: def.token,
    description: t(`mail.search.suggestions.${def.labelKey}`),
    appendSpace: !def.token.endsWith(':'),
  }))
  activeIndex.value = suggestions.value.length ? 0 : -1
  open.value = suggestions.value.length > 0
  activeContext = open.value ? context : null
}

function onInput(event: Event) {
  const target = event.target as HTMLInputElement
  const value = target.value
  const position = target.selectionStart ?? value.length
  emit('update:modelValue', value)
  emit('input', value)
  refreshSuggestions(value, position)
}

function onFocus() {
  if (blurTimer) {
    clearTimeout(blurTimer)
    blurTimer = undefined
  }
  const value = props.modelValue
  if (!value.trim()) {
    return
  }
  const position = inputEl.value?.selectionStart ?? value.length
  refreshSuggestions(value, position, true)
}

function onClick() {
  if (open.value) {
    return
  }
  const value = inputEl.value?.value ?? props.modelValue
  if (!value.trim()) {
    return
  }
  const position = inputEl.value?.selectionStart ?? value.length
  refreshSuggestions(value, position, true)
}

function onBlur() {
  if (blurTimer) {
    clearTimeout(blurTimer)
  }
  blurTimer = setTimeout(() => {
    blurTimer = undefined
    closeSuggestions()
  }, 120)
}

function choose(item: Suggestion) {
  const context = activeContext
  if (!context) {
    return
  }
  const result = completeSearchToken(
    props.modelValue,
    context,
    item.completedToken,
    item.appendSpace,
  )
  emit('update:modelValue', result.value)
  emit('input', result.value)
  if (debounceTimer) {
    clearTimeout(debounceTimer)
    debounceTimer = undefined
  }
  refreshSeq++
  closeSuggestions()
  void nextTick(() => {
    const el = inputEl.value
    if (!el) {
      return
    }
    el.focus()
    el.setSelectionRange(result.caret, result.caret)
  })
}

function emitSubmit() {
  closeSuggestions()
  emit('submit')
}

function onKeydown(event: KeyboardEvent) {
  if (event.isComposing || event.ctrlKey || event.metaKey || event.altKey) {
    return
  }
  const hasSuggestions = showSuggestions.value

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
    if (event.shiftKey || !hasSuggestions) {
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

  if (event.key === 'Escape' && open.value) {
    event.stopPropagation()
    closeSuggestions()
    return
  }

  if (event.key === 'Enter') {
    event.preventDefault()
    emitSubmit()
  }
}

function onDocumentClick(event: MouseEvent) {
  if (rootRef.value && !rootRef.value.contains(event.target as Node)) {
    closeSuggestions()
  }
}

onMounted(() => document.addEventListener('click', onDocumentClick))
onUnmounted(() => {
  document.removeEventListener('click', onDocumentClick)
  if (debounceTimer) {
    clearTimeout(debounceTimer)
  }
  if (blurTimer) {
    clearTimeout(blurTimer)
  }
})
</script>

<template>
  <div ref="rootRef" class="relative">
    <div
      class="flex w-full items-center overflow-hidden rounded-full border border-line bg-page transition-colors focus-within:border-primary"
      :class="size === 'sm' ? 'h-8 gap-1.5 px-2.5' : 'h-9 gap-2 px-3'"
    >
      <button
        type="button"
        class="grid shrink-0 place-items-center text-content-3 transition-colors hover:text-primary"
        :aria-label="t('common.search')"
        @mousedown.prevent
        @click="emitSubmit"
      >
        <svg
          :class="size === 'sm' ? 'h-3.5 w-3.5' : 'h-4 w-4'"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          stroke-width="2"
          stroke-linecap="round"
        >
          <circle cx="11" cy="11" r="7" />
          <path d="m20 20-3.5-3.5" />
        </svg>
      </button>
      <input
        ref="inputEl"
        :value="modelValue"
        type="search"
        autocomplete="off"
        spellcheck="false"
        enterkeyhint="search"
        role="combobox"
        aria-autocomplete="list"
        aria-haspopup="listbox"
        :aria-label="ariaLabel || placeholder"
        :aria-expanded="showSuggestions"
        :aria-controls="showSuggestions ? listboxId : undefined"
        :aria-activedescendant="showSuggestions && activeIndex >= 0 ? optionId(activeIndex) : undefined"
        :placeholder="placeholder"
        :class="size === 'sm' ? 'text-xs' : 'text-sm'"
        class="h-full w-full min-w-0 bg-transparent outline-none placeholder:text-content-3"
        @input="onInput"
        @focus="onFocus"
        @blur="onBlur"
        @click="onClick"
        @keydown="onKeydown"
      />
    </div>

    <div
      v-if="showSuggestions"
      :id="listboxId"
      role="listbox"
      :aria-label="t('mail.search.suggestions.label')"
      class="absolute left-0 right-0 top-full z-50 mt-1 max-h-80 overflow-y-auto rounded-xl border border-line bg-surface py-1 shadow-lg"
    >
      <button
        v-for="(item, index) in suggestions"
        :id="optionId(index)"
        :key="item.id"
        type="button"
        tabindex="-1"
        role="option"
        :aria-selected="index === activeIndex"
        class="flex w-full items-center gap-2 px-3 py-2 text-left transition-colors"
        :class="index === activeIndex ? 'bg-page text-content-1' : 'text-content-2 hover:bg-page'"
        @mousedown.prevent
        @mouseenter="activeIndex = index"
        @click="choose(item)"
      >
        <span class="min-w-0 flex-1">
          <span class="block truncate text-sm font-medium">{{ item.display }}</span>
          <span v-if="item.description" class="block truncate text-xs text-content-3">
            {{ item.description }}
          </span>
        </span>
        <kbd
          v-if="index === activeIndex"
          class="shrink-0 rounded border border-line px-1.5 py-0.5 text-[10px] font-normal text-content-3"
        >
          {{ t('mail.search.suggestions.tabToComplete') }}
        </kbd>
      </button>
    </div>
  </div>
</template>
