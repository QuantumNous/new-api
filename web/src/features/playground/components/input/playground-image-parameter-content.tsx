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
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { cn } from '@/lib/utils'

import {
  IMAGE_SIZE_OPTIONS,
  MAX_IMAGE_COUNT,
  MIN_IMAGE_COUNT,
} from '../../constants'
import {
  getAspectRatioForSize,
  getImageAspectRatioOptions,
  normalizeImageCountValue,
  normalizeParameterNumberValue,
  PLAYGROUND_PARAMETER_PANEL_SCROLL_CLASS,
  resolveSizeForAspectRatio,
} from '../../lib'
import type { PlaygroundConfig } from '../../types'

type PlaygroundImageParameterContentProps = {
  compact?: boolean
  config: PlaygroundConfig
  disabled?: boolean
  onConfigChange: <K extends keyof PlaygroundConfig>(
    key: K,
    value: PlaygroundConfig[K]
  ) => void
  /** Sizes published for the active model; built-in presets when absent. */
  sizeOptions?: readonly string[]
}

const CARD_CLASS =
  'border-border/70 bg-background/60 grid gap-2 rounded-lg border p-3'
const LABEL_CLASS = 'truncate text-sm leading-5 font-medium'
const DESCRIPTION_CLASS = 'text-muted-foreground text-xs leading-4'

export function PlaygroundImageParameterContent({
  compact = false,
  config,
  disabled,
  onConfigChange,
  sizeOptions,
}: PlaygroundImageParameterContentProps) {
  const { t } = useTranslation()
  const sizes = sizeOptions?.length ? sizeOptions : IMAGE_SIZE_OPTIONS
  const activeRatio = getAspectRatioForSize(config.size)

  const sizeItems = useMemo(
    () =>
      sizes.map((size) => {
        const ratio = getAspectRatioForSize(size)
        return { label: ratio ? `${size} · ${ratio}` : size, value: size }
      }),
    [sizes]
  )
  const ratioOptions = useMemo(() => getImageAspectRatioOptions(sizes), [sizes])

  // Normalizing a stored size that the model does not publish lives in the
  // always-mounted Playground root: this panel is only rendered while open,
  // so an effect here would leave an invalid size behind on the first send.

  return (
    <div
      className={cn(
        'grid gap-3',
        PLAYGROUND_PARAMETER_PANEL_SCROLL_CLASS,
        compact ? 'px-4 pb-4' : 'p-1'
      )}
    >
      <div className={CARD_CLASS}>
        <div className='min-w-0 space-y-1'>
          <div className='flex min-w-0 items-center gap-2'>
            <label className={LABEL_CLASS} htmlFor='playground-image-size'>
              {t('Image size')}
            </label>
            <Badge
              className='h-5 max-w-24 shrink-0 px-1.5 font-mono text-[11px]'
              variant='outline'
            >
              {config.size}
            </Badge>
          </div>
          <p className={DESCRIPTION_CLASS}>
            {t('Output resolution of the generated image')}
          </p>
        </div>
        <div
          aria-label={t('Aspect ratio')}
          className='flex flex-wrap gap-1.5'
          role='group'
        >
          {ratioOptions.map((option) => {
            const isActive = option.id === activeRatio
            return (
              <button
                aria-pressed={isActive}
                className={cn(
                  'h-7 min-w-12 rounded-md border px-2 text-xs font-medium transition-colors disabled:pointer-events-none disabled:opacity-50',
                  isActive
                    ? 'border-primary bg-primary text-primary-foreground'
                    : 'border-border/70 text-muted-foreground hover:bg-accent hover:text-foreground'
                )}
                disabled={disabled}
                key={option.id}
                onClick={() =>
                  onConfigChange(
                    'size',
                    resolveSizeForAspectRatio(
                      option.id,
                      config.size,
                      ratioOptions
                    )
                  )
                }
                title={option.sizes.join(' / ')}
                type='button'
              >
                {option.id}
              </button>
            )
          })}
        </div>
        <Select
          items={sizeItems}
          value={config.size}
          onValueChange={(value) => {
            if (typeof value === 'string') {
              onConfigChange('size', value)
            }
          }}
        >
          <SelectTrigger
            className='w-full'
            disabled={disabled}
            id='playground-image-size'
          >
            <SelectValue />
          </SelectTrigger>
          <SelectContent alignItemWithTrigger={false}>
            {sizeItems.map((item) => (
              <SelectItem key={item.value} value={item.value}>
                {item.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>

      <div className={CARD_CLASS}>
        <div className='min-w-0 space-y-1'>
          <div className='flex min-w-0 items-center gap-2'>
            <label className={LABEL_CLASS} htmlFor='playground-image-count'>
              {t('Number of images')}
            </label>
            <Badge
              className='h-5 max-w-24 shrink-0 px-1.5 font-mono text-[11px]'
              variant='outline'
            >
              {config.n}
            </Badge>
          </div>
          <p className={DESCRIPTION_CLASS}>
            {t('How many images to generate')}
          </p>
        </div>
        <Input
          disabled={disabled}
          id='playground-image-count'
          inputMode='numeric'
          max={MAX_IMAGE_COUNT}
          min={MIN_IMAGE_COUNT}
          onChange={(event) =>
            onConfigChange('n', normalizeImageCountValue(event.target.value))
          }
          step={1}
          type='number'
          value={config.n}
        />
      </div>

      <div className={CARD_CLASS}>
        <div className='min-w-0 space-y-1'>
          <div className='flex min-w-0 items-center gap-2'>
            <label className={LABEL_CLASS} htmlFor='playground-image-seed'>
              {t('Seed')}
            </label>
            <Badge
              className='h-5 max-w-24 shrink-0 px-1.5 font-mono text-[11px]'
              variant='outline'
            >
              {config.image_seed === null
                ? t('Not set')
                : String(config.image_seed)}
            </Badge>
          </div>
          <p className={DESCRIPTION_CLASS}>
            {t('Keeps compatible responses more repeatable')}
          </p>
        </div>
        <Input
          disabled={disabled}
          id='playground-image-seed'
          inputMode='numeric'
          max={2147483647}
          min={0}
          onChange={(event) =>
            onConfigChange(
              'image_seed',
              normalizeParameterNumberValue('seed', event.target.value)
            )
          }
          step={1}
          type='number'
          value={config.image_seed ?? ''}
        />
      </div>

      <div className={CARD_CLASS}>
        <div className='min-w-0 space-y-1'>
          <label
            className={LABEL_CLASS}
            htmlFor='playground-image-negative-prompt'
          >
            {t('Negative prompt')}
          </label>
          <p className={DESCRIPTION_CLASS}>
            {t('Describe what to avoid in the generated image')}
          </p>
        </div>
        <Input
          disabled={disabled}
          id='playground-image-negative-prompt'
          onChange={(event) =>
            onConfigChange('negative_prompt', event.target.value)
          }
          value={config.negative_prompt}
        />
      </div>

      <div className={CARD_CLASS}>
        <div className='flex items-start justify-between gap-3'>
          <div className='min-w-0 space-y-1'>
            <div className={LABEL_CLASS}>{t('Prompt extension')}</div>
            <p className={DESCRIPTION_CLASS}>
              {t('Let the model rewrite the prompt before generating')}
            </p>
          </div>
          <Switch
            aria-label={t('Prompt extension')}
            checked={config.prompt_extend}
            disabled={disabled}
            onCheckedChange={(checked) =>
              onConfigChange('prompt_extend', checked)
            }
            size='sm'
          />
        </div>
      </div>

      <div className={CARD_CLASS}>
        <div className='flex items-start justify-between gap-3'>
          <div className='min-w-0 space-y-1'>
            <div className={LABEL_CLASS}>{t('Watermark')}</div>
            <p className={DESCRIPTION_CLASS}>
              {t('Add a watermark to the generated image')}
            </p>
          </div>
          <Switch
            aria-label={t('Watermark')}
            checked={config.watermark}
            disabled={disabled}
            onCheckedChange={(checked) => onConfigChange('watermark', checked)}
            size='sm'
          />
        </div>
      </div>
    </div>
  )
}
