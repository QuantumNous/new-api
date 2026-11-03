/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.
*/
import { describe, expect, test } from 'bun:test'
import { RoutingVisualizer } from '../components/routing-visualizer'
import { Hero } from '../components/sections/hero'

describe('Hero & Routing Visualizer Components', () => {
  test('RoutingVisualizer component is defined', () => {
    expect(RoutingVisualizer).toBeDefined()
    expect(typeof RoutingVisualizer).toBe('function')
  })

  test('Hero section component is defined', () => {
    expect(Hero).toBeDefined()
    expect(typeof Hero).toBe('function')
  })
})
