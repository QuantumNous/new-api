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
/** The model names of a comma separated list, trimmed, once each. */
export function splitModels(models: string): string[] {
  const names: string[] = []
  for (const part of models.split(',')) {
    const name = part.trim()
    if (name && !names.includes(name)) names.push(name)
  }
  return names
}

export function joinModels(names: string[]): string {
  return names.join(',')
}

/** The chosen models that are not among the ones the platform offers. */
export function unavailableModels(
  selected: string[],
  available: string[]
): string[] {
  return selected.filter((name) => !available.includes(name))
}
