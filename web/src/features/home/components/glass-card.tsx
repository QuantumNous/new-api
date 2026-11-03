/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.
*/
import { type ComponentPropsWithoutRef, forwardRef } from 'react'

import { cn } from '@/lib/utils'

export interface GlassCardProps extends ComponentPropsWithoutRef<'div'> {
  glow?: boolean
  interactive?: boolean
}

export const GlassCard = forwardRef<HTMLDivElement, GlassCardProps>(
  ({ className, glow = false, interactive = false, children, ...props }, ref) => {
    return (
      <div
        ref={ref}
        className={cn(
          'relative rounded-2xl border transition-all duration-300',
          'bg-background/80 dark:bg-zinc-900/50 backdrop-blur-xl',
          'border-border/60 dark:border-white/[0.08]',
          'shadow-[0_4px_24px_-4px_rgba(0,0,0,0.04),0_1px_2px_rgba(0,0,0,0.02)]',
          'dark:shadow-[0_8px_32px_-8px_rgba(0,0,0,0.45)]',
          interactive && [
            'hover:-translate-y-0.5 hover:border-border',
            'hover:shadow-[0_12px_36px_-6px_rgba(0,0,0,0.08)]',
            'dark:hover:border-white/[0.16] dark:hover:shadow-[0_16px_44px_-8px_rgba(0,0,0,0.6)]',
          ],
          glow && 'before:pointer-events-none before:absolute before:-inset-px before:rounded-2xl before:border before:border-primary/20 before:opacity-0 hover:before:opacity-100 before:transition-opacity',
          className
        )}
        {...props}
      >
        {children}
      </div>
    )
  }
)
GlassCard.displayName = 'GlassCard'
