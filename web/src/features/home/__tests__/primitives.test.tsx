/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.
*/
import { describe, expect, test } from 'bun:test'
import { AmbientMesh } from '../components/ambient-mesh'
import { GlassCard } from '../components/glass-card'

describe('Home design system primitives', () => {
  test('AmbientMesh is defined and renders as a component', () => {
    expect(AmbientMesh).toBeDefined()
    expect(typeof AmbientMesh).toBe('object') // memo component is an object with $$typeof
  })

  test('GlassCard is defined and forwardRef callable', () => {
    expect(GlassCard).toBeDefined()
    expect(GlassCard.displayName).toBe('GlassCard')
  })
})
