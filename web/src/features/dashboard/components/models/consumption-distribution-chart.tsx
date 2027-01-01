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
import { VChart } from '@visactor/react-vchart'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Skeleton } from '@/components/ui/skeleton'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { useThemeCustomization } from '@/context/theme-customization-provider'
import { useUsageMetrics } from '@/features/dashboard/hooks/use-dashboard-config'
import type {
  DashboardChartPreferences,
  ProcessedChartData,
  UsageMetric,
} from '@/features/dashboard/types'
import { useChartTheme } from '@/lib/use-chart-theme'
import { VCHART_OPTION } from '@/lib/vchart'

interface ConsumptionDistributionChartProps {
  charts: ProcessedChartData
  preferences: DashboardChartPreferences
  metric: UsageMetric
}

export function ConsumptionDistributionChart(
  props: ConsumptionDistributionChartProps
) {
  const { t } = useTranslation()
  const { resolvedTheme, themeReady } = useChartTheme()
  const { customization } = useThemeCustomization()
  const [view, setView] = useState<string>(
    props.preferences.modelAnalyticsChart
  )
  const [quotaView, setQuotaView] = useState<string>(
    props.preferences.consumptionDistributionChart
  )
  const quota = props.metric === 'quota'
  const active = quota ? quotaView : view
  const metrics = useUsageMetrics()
  const charts = props.charts
  const tabs = [
    ...(quota
      ? [
          { id: 'bar', label: t('Bar Chart'), spec: charts.spec_line },
          { id: 'area', label: t('Area Chart'), spec: charts.spec_area },
        ]
      : [{ id: 'trend', label: t('Trend'), spec: charts.spec_model_line }]),
    { id: 'proportion', label: t('Share'), spec: charts.spec_pie },
    { id: 'top', label: t('Ranking'), spec: charts.spec_rank_bar },
  ]
  const selected = tabs.find((tab) => tab.id === active) ?? tabs[0]
  return (
    <section className='bg-card min-w-0 overflow-hidden rounded-[min(1.5rem,var(--radius)*2.5)] border'>
      <div className='flex flex-wrap items-center justify-between gap-2 border-b px-3 py-2 sm:px-4 sm:py-3'>
        <h3 className='text-sm font-semibold'>
          {t('Model')} · {metrics[props.metric].title}
        </h3>
        <Tabs
          className='max-w-full overflow-x-auto overflow-y-hidden'
          value={active}
          onValueChange={quota ? setQuotaView : setView}
        >
          <TabsList
            className='rounded-3xl *:rounded-3xl'
            aria-label={t('Chart type')}
          >
            {tabs.map((tab) => (
              <TabsTrigger
                key={tab.id}
                value={tab.id}
                className='px-2.5 text-xs'
              >
                {tab.label}
              </TabsTrigger>
            ))}
          </TabsList>
        </Tabs>
      </div>
      <div
        className='h-80 p-2 sm:h-96'
        role='img'
        aria-label={`${metrics[props.metric].title} · ${selected.label}`}
      >
        {themeReady ? (
          <VChart
            key={[
              active,
              props.metric,
              resolvedTheme,
              customization.preset,
            ].join('-')}
            spec={{
              ...selected.spec,
              theme: resolvedTheme,
              background: 'transparent',
            }}
            option={VCHART_OPTION}
          />
        ) : (
          <Skeleton className='size-full' />
        )}
      </div>
    </section>
  )
}
