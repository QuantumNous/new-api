/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.
*/
import { memo } from 'react'

export const AmbientMesh = memo(function AmbientMesh() {
  return (
    <div aria-hidden className='pointer-events-none absolute inset-0 -z-10 overflow-hidden'>
      {/* Dynamic ambient color pools */}
      <div
        className='absolute -top-[20%] left-1/2 -z-10 h-[680px] w-[1000px] -translate-x-1/2 rounded-full opacity-35 blur-[120px] dark:opacity-20'
        style={{
          background:
            'radial-gradient(ellipse at center, rgba(99, 102, 241, 0.45) 0%, rgba(168, 85, 247, 0.3) 35%, rgba(59, 130, 246, 0.15) 70%, transparent 100%)',
        }}
      />
      <div
        className='absolute top-[30%] -left-[10%] -z-10 h-[500px] w-[600px] rounded-full opacity-20 blur-[130px] dark:opacity-10'
        style={{
          background: 'radial-gradient(circle, rgba(14, 165, 233, 0.4) 0%, transparent 70%)',
        }}
      />
      <div
        className='absolute top-[40%] -right-[10%] -z-10 h-[500px] w-[600px] rounded-full opacity-25 blur-[140px] dark:opacity-15'
        style={{
          background: 'radial-gradient(circle, rgba(217, 70, 239, 0.3) 0%, transparent 70%)',
        }}
      />

      {/* Modern blueprint grid with radial fade */}
      <div className='absolute inset-0 -z-10 bg-[linear-gradient(to_right,var(--border)_1px,transparent_1px),linear-gradient(to_bottom,var(--border)_1px,transparent_1px)] bg-[size:4rem_4rem] [mask-image:radial-gradient(ellipse_60%_50%_at_50%_35%,#000_30%,transparent_100%)] opacity-[0.07] dark:opacity-[0.14]' />
    </div>
  )
})
