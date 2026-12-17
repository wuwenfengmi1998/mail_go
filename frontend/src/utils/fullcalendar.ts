import classicThemePlugin from '@fullcalendar/vue3/themes/classic'
import dayGridPlugin from '@fullcalendar/vue3/daygrid'
import timeGridPlugin from '@fullcalendar/vue3/timegrid'
import listPlugin from '@fullcalendar/vue3/list'
import interactionPlugin from '@fullcalendar/vue3/interaction'
import zhCnLocale from '@fullcalendar/vue3/locales/zh-cn'
import jaLocale from '@fullcalendar/vue3/locales/ja'
import enLocale from '@fullcalendar/vue3/locales/en'
import '@fullcalendar/vue3/skeleton.css'
import '@fullcalendar/vue3/themes/classic/theme.css'
import '@fullcalendar/vue3/themes/classic/palette.css'

export const fullCalendarPlugins = [
  classicThemePlugin,
  dayGridPlugin,
  timeGridPlugin,
  listPlugin,
  interactionPlugin,
]

export const fullCalendarLocales = [zhCnLocale, jaLocale, enLocale]

export function fullCalendarLocale(locale: string): string {
  if (locale.startsWith('zh')) {
    return 'zh-cn'
  }
  if (locale.startsWith('ja')) {
    return 'ja'
  }
  return 'en'
}

export function pad2(value: number): string {
  return String(value).padStart(2, '0')
}

// 将 Date 转为 <input type="datetime-local"> 使用的本地时间字符串
export function toDateTimeLocal(value: Date | string | null | undefined): string {
  if (!value) {
    return ''
  }
  const date = typeof value === 'string' ? new Date(value) : value
  if (Number.isNaN(date.getTime())) {
    return ''
  }
  return `${date.getFullYear()}-${pad2(date.getMonth() + 1)}-${pad2(date.getDate())}T${pad2(date.getHours())}:${pad2(date.getMinutes())}`
}

// 将 Date 转为 <input type="date"> 使用的本地日期字符串
export function toDateInput(value: Date | string | null | undefined): string {
  if (!value) {
    return ''
  }
  if (typeof value === 'string' && /^\d{4}-\d{2}-\d{2}$/.test(value)) {
    return value
  }
  // FullCalendar 传入的纯日期字符串按本地日期处理，避免时区偏移
  if (typeof value === 'string' && /^\d{4}-\d{2}-\d{2}/.test(value) && !value.includes('T')) {
    return value.slice(0, 10)
  }
  const date = typeof value === 'string' ? new Date(value) : value
  if (Number.isNaN(date.getTime())) {
    return ''
  }
  return `${date.getFullYear()}-${pad2(date.getMonth() + 1)}-${pad2(date.getDate())}`
}

export function addDaysToDateString(dateStr: string, days: number): string {
  const [year = 1970, month = 1, day = 1] = dateStr.split('-').map(Number)
  const date = new Date(year, month - 1, day)
  date.setDate(date.getDate() + days)
  return `${date.getFullYear()}-${pad2(date.getMonth() + 1)}-${pad2(date.getDate())}`
}

export function isDateOnlyString(value: string): boolean {
  return /^\d{4}-\d{2}-\d{2}$/.test(value)
}

export function todayDateString(): string {
  return toDateInput(new Date())
}

export function toTimeInput(value: Date | string | null | undefined): string {
  if (!value) {
    return ''
  }
  if (typeof value === 'string' && isDateOnlyString(value)) {
    return ''
  }
  const date = typeof value === 'string' ? new Date(value) : value
  if (Number.isNaN(date.getTime())) {
    return ''
  }
  return `${pad2(date.getHours())}:${pad2(date.getMinutes())}`
}

export function parseLocalDate(dateStr: string): Date | null {
  if (!isDateOnlyString(dateStr)) {
    return null
  }
  const [year, month, day] = dateStr.split('-').map(Number)
  if (!year || !month || !day) {
    return null
  }
  return new Date(year, month - 1, day)
}

export function combineLocalDate(dateStr: string, timeStr: string): Date | null {
  const base = parseLocalDate(dateStr)
  if (!base) {
    return null
  }
  if (!timeStr) {
    return base
  }
  const [hour, minute] = timeStr.split(':').map(Number)
  base.setHours(hour ?? 0, minute ?? 0, 0, 0)
  return base
}

export function diffDateStrings(start: string, end: string): number {
  const a = parseLocalDate(start)
  const b = parseLocalDate(end)
  if (!a || !b) {
    return 0
  }
  return Math.round((b.getTime() - a.getTime()) / 86400000)
}
