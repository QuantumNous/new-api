/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
// Every date and hour on the stats page is Beijing time (UTC+8), whatever
// the browser's time zone. Days are counted on the Beijing calendar: day N
// starts at unix second N * 86400 - 8h. Nothing here reads local time.

import type { UsageGranularity } from '../types'

const DAY_SECONDS = 86_400
const HOUR_SECONDS = 3_600
export const BEIJING_OFFSET_SECONDS = 8 * HOUR_SECONDS

/** The only tz value the usage API accepts. */
export const USAGE_TZ = '+08:00'

/** Longest ranges the API answers (contract: hour 31 days, day 366 days). */
export const MAX_HOURLY_DAYS = 31
export const MAX_DAILY_DAYS = 366

export type UsagePreset =
  | 'today'
  | 'yesterday'
  | 'last7'
  | 'thisMonth'
  | 'lastMonth'
  | 'custom'

export const USAGE_PRESETS: UsagePreset[] = [
  'today',
  'yesterday',
  'last7',
  'thisMonth',
  'lastMonth',
  'custom',
]

export type UsageTimeSelection = {
  preset: UsagePreset
  /** Custom range, YYYY-MM-DD on the Beijing calendar; the end day counts. */
  customStart: string
  customEnd: string
  /** Custom range only: start at startHour, end after endHour (inclusive). */
  hourPrecise: boolean
  startHour: number
  endHour: number
}

/** i18n key and values of a range the page refuses to send. */
export type UsageRangeError = {
  key: string
  values?: Record<string, string | number>
}

export type ResolvedUsageRange = {
  /** Unix seconds on the hour, [start, end); NaN when dates are missing. */
  start: number
  end: number
  days: number
  hours: number
  error: UsageRangeError | null
}

type CivilDate = { year: number; month: number; day: number }

/** Beijing calendar day number of a unix second. */
export function beijingDay(unixSeconds: number): number {
  return Math.floor((unixSeconds + BEIJING_OFFSET_SECONDS) / DAY_SECONDS)
}

/** Unix second of 00:00 Beijing time of a day number. */
export function dayStart(day: number): number {
  return day * DAY_SECONDS - BEIJING_OFFSET_SECONDS
}

function civilOf(day: number): CivilDate {
  const date = new Date(day * DAY_SECONDS * 1000)
  return {
    year: date.getUTCFullYear(),
    month: date.getUTCMonth() + 1,
    day: date.getUTCDate(),
  }
}

function dayOfCivil(year: number, month: number, day: number): number {
  return Math.round(Date.UTC(year, month - 1, day) / 1000 / DAY_SECONDS)
}

const pad = (value: number) => String(value).padStart(2, '0')

/** YYYY-MM-DD of a day number (the value of a date input). */
export function formatDateInput(day: number): string {
  const civil = civilOf(day)
  return `${civil.year}-${pad(civil.month)}-${pad(civil.day)}`
}

/** Day number of a YYYY-MM-DD date input value, null when not a date. */
export function parseDateInput(value: string): number | null {
  const match = /^(\d{4})-(\d{2})-(\d{2})$/.exec(value)
  if (!match) return null
  const [year, month, day] = match.slice(1).map(Number)
  const result = dayOfCivil(year, month, day)
  return formatDateInput(result) === value ? result : null
}

/** First and last day (inclusive) of a preset, relative to today. */
function presetDays(
  preset: Exclude<UsagePreset, 'custom'>,
  today: number
): [number, number] {
  const civil = civilOf(today)
  switch (preset) {
    case 'today':
      return [today, today]
    case 'yesterday':
      return [today - 1, today - 1]
    case 'last7':
      return [today - 6, today]
    case 'thisMonth':
      return [dayOfCivil(civil.year, civil.month, 1), today]
    case 'lastMonth': {
      const firstOfThisMonth = dayOfCivil(civil.year, civil.month, 1)
      // Date.UTC rolls month 0 back to December of the year before.
      return [dayOfCivil(civil.year, civil.month - 1, 1), firstOfThisMonth - 1]
    }
  }
}

/** First and last day of the selection, NaN where a custom date is missing. */
export function selectionDays(
  selection: UsageTimeSelection,
  nowSeconds: number
): [number, number] {
  const today = beijingDay(nowSeconds)
  if (selection.preset !== 'custom') {
    return presetDays(selection.preset, today)
  }
  return [
    parseDateInput(selection.customStart) ?? Number.NaN,
    parseDateInput(selection.customEnd) ?? Number.NaN,
  ]
}

function rangeError(
  selection: UsageTimeSelection,
  granularity: UsageGranularity,
  days: [number, number],
  bounds: { start: number; end: number; today: number }
): UsageRangeError | null {
  const [firstDay, lastDay] = days
  const hourPrecise = selection.preset === 'custom' && selection.hourPrecise
  const dayCount = lastDay - firstDay + 1
  if (Number.isNaN(firstDay) || Number.isNaN(lastDay)) {
    return { key: 'Choose a start date and an end date' }
  }
  if (lastDay > bounds.today) {
    return {
      key: 'The end date cannot be later than today ({{today}})',
      values: { today: formatDateInput(bounds.today).slice(5) },
    }
  }
  if (firstDay > lastDay) {
    return { key: 'The start date cannot be later than the end date' }
  }
  if (hourPrecise && bounds.start >= bounds.end) {
    return { key: 'The end hour cannot be earlier than the start hour' }
  }
  if (
    granularity === 'hour' &&
    bounds.end - bounds.start > MAX_HOURLY_DAYS * DAY_SECONDS
  ) {
    return {
      key: 'Hourly stats cover at most {{max}} days; {{days}} days are selected. Shorten the range or switch to daily.',
      values: { max: MAX_HOURLY_DAYS, days: dayCount },
    }
  }
  if (granularity === 'day' && dayCount > MAX_DAILY_DAYS) {
    return {
      key: 'Daily stats cover at most {{max}} days; {{days}} days are selected. Shorten the range.',
      values: { max: MAX_DAILY_DAYS, days: dayCount },
    }
  }
  if (
    granularity === 'day' &&
    ((bounds.start + BEIJING_OFFSET_SECONDS) % DAY_SECONDS !== 0 ||
      (bounds.end + BEIJING_OFFSET_SECONDS) % DAY_SECONDS !== 0)
  ) {
    // The API sums whole Beijing days only.
    return {
      key: 'Daily stats run from 00:00 to 24:00. Switch to hourly or turn off exact hours.',
    }
  }
  return null
}

/**
 * The [start, end) unix seconds of a time selection, or why it cannot be
 * sent. The end day counts in full; exact hours count the end hour.
 */
export function resolveUsageRange(
  selection: UsageTimeSelection,
  granularity: UsageGranularity,
  nowSeconds: number
): ResolvedUsageRange {
  const today = beijingDay(nowSeconds)
  const days = selectionDays(selection, nowSeconds)
  const hourPrecise = selection.preset === 'custom' && selection.hourPrecise
  const start =
    dayStart(days[0]) + (hourPrecise ? selection.startHour * HOUR_SECONDS : 0)
  const end = hourPrecise
    ? dayStart(days[1]) + (selection.endHour + 1) * HOUR_SECONDS
    : dayStart(days[1] + 1)
  return {
    start,
    end,
    days: days[1] - days[0] + 1,
    hours: (end - start) / HOUR_SECONDS,
    error: rangeError(selection, granularity, days, { start, end, today }),
  }
}

/**
 * MM-DD HH:00 of a range point in Beijing time (YYYY-MM-DD outside the
 * current year). An end point on midnight reads as 24:00 of the day before.
 */
export function formatRangePoint(
  unixSeconds: number,
  options: { isEnd: boolean; nowSeconds: number }
): string {
  let day = beijingDay(unixSeconds)
  let hour = Math.floor(
    ((unixSeconds + BEIJING_OFFSET_SECONDS) % DAY_SECONDS) / HOUR_SECONDS
  )
  if (options.isEnd && hour === 0) {
    day -= 1
    hour = 24
  }
  return `${formatDay(day, options.nowSeconds)} ${pad(hour)}:00`
}

/** MM-DD of a day (YYYY-MM-DD outside the current Beijing year). */
export function formatDay(day: number, nowSeconds: number): string {
  const date = formatDateInput(day)
  const sameYear = civilOf(day).year === civilOf(beijingDay(nowSeconds)).year
  return sameYear ? date.slice(5) : date
}

/** Label of a table period: MM-DD for a day, MM-DD HH:00–HH:00 otherwise. */
export function formatPeriod(
  start: number,
  end: number,
  nowSeconds: number
): string {
  const day = beijingDay(start)
  if (end - start === DAY_SECONDS && dayStart(day) === start) {
    return formatDay(day, nowSeconds)
  }
  const startHour = Math.floor((start - dayStart(day)) / HOUR_SECONDS)
  const endHour = Math.round((end - dayStart(day)) / HOUR_SECONDS)
  return `${formatDay(day, nowSeconds)} ${pad(startHour)}:00–${pad(endHour)}:00`
}

/** MM-DD HH:MM of a unix second in Beijing time. */
export function formatBeijingMinute(
  unixSeconds: number,
  nowSeconds: number
): string {
  const day = beijingDay(unixSeconds)
  const secondsOfDay = unixSeconds - dayStart(day)
  const hour = Math.floor(secondsOfDay / HOUR_SECONDS)
  const minute = Math.floor((secondsOfDay % HOUR_SECONDS) / 60)
  return `${formatDay(day, nowSeconds)} ${pad(hour)}:${pad(minute)}`
}
