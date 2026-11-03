/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.
*/
import { describe, expect, test } from 'bun:test'
import { Stats } from '../components/sections/stats'

describe('Stats Section Component', () => {
  test('Stats component is defined', () => {
    expect(Stats).toBeDefined()
    expect(typeof Stats).toBe('function')
  })
})
