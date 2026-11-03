/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.
*/
import { describe, expect, test } from 'bun:test'
import { Features } from '../components/sections/features'

describe('Features Section Component', () => {
  test('Features component is defined', () => {
    expect(Features).toBeDefined()
    expect(typeof Features).toBe('function')
  })
})
