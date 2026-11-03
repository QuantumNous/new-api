/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.
*/
import { useState, useEffect } from 'react'
import { useTranslation } from 'react-i18next'
import { Activity, ArrowUpRight, Cpu, Network, ShieldCheck, Zap } from 'lucide-react'

import { Badge } from '@/components/ui/badge'
import { GlassCard } from './glass-card'

interface UpstreamNode {
  id: string
  name: string
  provider: string
  latency: number
  status: 'healthy' | 'routing'
  trafficPercent: number
  p99: number
}

const NODES: UpstreamNode[] = [
  {
    id: 'node-openai',
    name: 'gpt-5.6 / gpt-4o',
    provider: 'OpenAI Cluster',
    latency: 18,
    status: 'routing',
    trafficPercent: 42,
    p99: 178,
  },
  {
    id: 'node-claude',
    name: 'claude-3-7-sonnet',
    provider: 'Anthropic Fabric',
    latency: 22,
    status: 'healthy',
    trafficPercent: 36,
    p99: 162,
  },
  {
    id: 'node-deepseek',
    name: 'deepseek-r1 / v3',
    provider: 'High-Throughput Pool',
    latency: 12,
    status: 'healthy',
    trafficPercent: 22,
    p99: 89,
  },
]

export function RoutingVisualizer() {
  const { t } = useTranslation()
  const [activeTab, setActiveTab] = useState<'stream' | 'metrics' | 'request'>('stream')
  const [activeNodeIndex, setActiveNodeIndex] = useState(0)
  const [tokensStreamed, setTokensStreamed] = useState(148)

  useEffect(() => {
    const timer = setInterval(() => {
      setActiveNodeIndex((prev) => (prev + 1) % NODES.length)
      setTokensStreamed((prev) => prev + Math.floor(Math.random() * 8) + 3)
    }, 2800)
    return () => clearInterval(timer)
  }, [])

  const currentNode = NODES[activeNodeIndex]

  return (
    <GlassCard glow className='w-full max-w-2xl overflow-hidden p-0'>
      {/* Top Bar: Gateway Live Telemetry */}
      <div className='flex items-center justify-between border-b border-border/40 bg-muted/20 px-4 py-3 dark:border-white/[0.06] dark:bg-white/[0.02]'>
        <div className='flex items-center gap-2'>
          <span className='relative flex size-2'>
            <span className='absolute inline-flex h-full w-full animate-ping rounded-full bg-emerald-400 opacity-75' />
            <span className='relative inline-flex size-2 rounded-full bg-emerald-500' />
          </span>
          <span className='font-mono text-xs font-medium tracking-tight text-foreground/90'>
            HMaas Intelligent Routing Fabric
          </span>
        </div>
        <div className='flex items-center gap-2 font-mono text-[11px] text-muted-foreground'>
          <span className='hidden sm:inline-flex items-center gap-1 rounded bg-background/60 px-2 py-0.5 border border-border/40'>
            <Zap className='size-3 text-amber-500' />
            14ms Gateway Overhead
          </span>
          <Badge variant='outline' className='border-emerald-500/30 bg-emerald-500/10 text-emerald-600 dark:text-emerald-400 text-[10px] h-5'>
            Active
          </Badge>
        </div>
      </div>

      {/* Main Visualizer Body */}
      <div className='p-5 space-y-4'>
        {/* Dynamic Topology Dispatch Lanes */}
        <div className='grid gap-2.5 sm:grid-cols-3'>
          {NODES.map((node, idx) => {
            const isSelected = idx === activeNodeIndex
            return (
              <div
                key={node.id}
                onClick={() => setActiveNodeIndex(idx)}
                className={`group relative cursor-pointer rounded-xl border p-3 transition-all duration-300 ${
                  isSelected
                    ? 'border-primary/50 bg-primary/[0.04] shadow-xs dark:bg-primary/[0.08]'
                    : 'border-border/40 bg-muted/10 hover:border-border/80 hover:bg-muted/25 dark:border-white/[0.06]'
                }`}
              >
                <div className='flex items-center justify-between mb-1.5'>
                  <span className='text-[10px] font-mono uppercase tracking-wider text-muted-foreground'>
                    {node.provider}
                  </span>
                  <div className={`size-1.5 rounded-full ${isSelected ? 'bg-primary animate-pulse' : 'bg-muted-foreground/40'}`} />
                </div>
                <div className='font-mono text-xs font-semibold text-foreground truncate'>
                  {node.name}
                </div>
                <div className='mt-2.5 flex items-center justify-between text-[11px] font-mono text-muted-foreground'>
                  <span>P99 {node.p99}ms</span>
                  <span className='font-semibold text-foreground/80'>{node.trafficPercent}% Load</span>
                </div>
                {isSelected && (
                  <div className='absolute -bottom-px left-4 right-4 h-0.5 bg-gradient-to-r from-transparent via-primary to-transparent' />
                )}
              </div>
            )
          })}
        </div>

        {/* Live Execution & Pipeline Console */}
        <div className='rounded-xl border border-border/40 bg-zinc-950 p-4 font-mono text-xs text-zinc-300 shadow-inner dark:border-white/[0.06]'>
          <div className='flex items-center justify-between border-b border-zinc-800 pb-2.5 mb-3 text-[11px] text-zinc-400'>
            <div className='flex items-center gap-2'>
              <button
                type='button'
                onClick={() => setActiveTab('stream')}
                className={`transition-colors cursor-pointer ${activeTab === 'stream' ? 'text-zinc-100 font-semibold' : 'hover:text-zinc-300'}`}
              >
                Live Token Stream
              </button>
              <span className='text-zinc-700'>/</span>
              <button
                type='button'
                onClick={() => setActiveTab('metrics')}
                className={`transition-colors cursor-pointer ${activeTab === 'metrics' ? 'text-zinc-100 font-semibold' : 'hover:text-zinc-300'}`}
              >
                Zero-Downtime Failover
              </button>
            </div>
            <span className='text-zinc-500 text-[10px]'>SSE Protocol · HTTP/2</span>
          </div>

          {activeTab === 'stream' ? (
            <div className='space-y-2 text-[11.5px] leading-relaxed'>
              <div className='flex items-center gap-2 text-zinc-500'>
                <span className='text-emerald-400'>POST</span>
                <span>/v1/chat/completions</span>
                <span className='ml-auto text-zinc-600'>upstream &rarr; {currentNode.name}</span>
              </div>
              <div className='text-zinc-400 pl-2 border-l border-zinc-800'>
                <span className='text-amber-300/90'>data:</span> &#123;&quot;id&quot;: &quot;chatcmpl-hmaas-{activeNodeIndex}&quot;, &quot;model&quot;: &quot;{currentNode.name}&quot;, &quot;delta&quot;: &#123;&quot;content&quot;: &quot;Optimizing enterprise inference at scale...&quot;&#125;&#125;
              </div>
              <div className='flex items-center justify-between pt-2 border-t border-zinc-900 text-zinc-500 text-[10px]'>
                <span className='flex items-center gap-1.5'>
                  <Cpu className='size-3 text-primary' />
                  Streaming Throughput: <strong className='text-zinc-300 font-normal'>{tokensStreamed} tokens/sec</strong>
                </span>
                <span className='flex items-center gap-1 text-emerald-400'>
                  <ShieldCheck className='size-3' />
                  Deterministic Metering Active
                </span>
              </div>
            </div>
          ) : (
            <div className='space-y-2 text-[11.5px] leading-relaxed'>
              <div className='text-zinc-400'>
                <span className='text-blue-400'>[Health Probe]</span> Continuous synthetic probing across 3 cloud regions
              </div>
              <div className='text-zinc-400'>
                <span className='text-emerald-400'>[Circuit Breaker]</span> Error rate &lt; 0.01% · Automatic seamless upstream failover enabled
              </div>
              <div className='flex items-center justify-between pt-2 border-t border-zinc-900 text-zinc-500 text-[10px]'>
                <span>Zero client connection drops</span>
                <span className='text-zinc-400'>SLA Target: 99.99%</span>
              </div>
            </div>
          )}
        </div>
      </div>
    </GlassCard>
  )
}
