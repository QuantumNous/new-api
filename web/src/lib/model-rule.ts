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
const REGEX_PREFIX = 're:'

/** A null pattern means an exact name. The server validates Go regex syntax. */
export function modelRegexPattern(rule: string): string | null {
  return rule.startsWith(REGEX_PREFIX) ? rule.slice(REGEX_PREFIX.length) : null
}

/** A regex owns the rest of its line, including commas in e.g. {1,3}. */
export function splitModelRules(value: string): string[] {
  return value.split('\n').flatMap((line) => {
    const rules: string[] = []
    let rest = line
    while (modelRegexPattern(rest.trimStart()) === null) {
      const comma = rest.search(/[,，]/)
      if (comma < 0) break
      rules.push(rest.slice(0, comma))
      rest = rest.slice(comma + 1)
    }
    rules.push(rest)
    return rules
  })
}
