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
// The upstream's own words on a failed attempt (contract section 5.4): where
// the failure came from (error_source) and the message, shown side by side
// with the classification. Wording never names our internal architecture:
// the vendor sees "service layer" or the upstream.

/** error_source values, as i18n keys of their labels. */
export const ERROR_SOURCE_LABEL_KEYS: Record<string, string> = {
  upstream: 'Upstream returned an error',
  stream: 'Upstream stream interrupted',
  timeout: 'Timed out by the service layer',
  canceled: 'Canceled by the service layer',
  network: 'Could not connect to the upstream',
}

/** The i18n key of an error source, or null for one we do not know (shown as written). */
export function errorSourceLabelKey(source: string): string | null {
  return ERROR_SOURCE_LABEL_KEYS[source] ?? null
}

/** Characters of the error message a list row shows. */
export const ERROR_SUMMARY_LENGTH = 80

/** The first `length` characters of a message, with an ellipsis when cut. */
export function summarizeErrorMessage(
  message: string,
  length = ERROR_SUMMARY_LENGTH
): string {
  const characters = [...message]
  if (characters.length <= length) return message
  return `${characters.slice(0, length).join('')}…`
}

/**
 * A message that is a JSON object or array, indented for reading; any other
 * text as it is.
 */
export function formatUpstreamErrorMessage(message: string): string {
  const trimmed = message.trim()
  if (!trimmed.startsWith('{') && !trimmed.startsWith('[')) return message
  try {
    return JSON.stringify(JSON.parse(trimmed), null, 2)
  } catch {
    return message
  }
}
