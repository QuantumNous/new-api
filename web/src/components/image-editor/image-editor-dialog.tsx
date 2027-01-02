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
import {
  FlipHorizontal2Icon,
  FlipVertical2Icon,
  Loader2Icon,
  RotateCcwIcon,
  RotateCwIcon,
  Undo2Icon,
} from 'lucide-react'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import {
  ASPECT_PRESETS,
  FULL_CROP,
  IDENTITY_EDIT,
  MAX_EDIT_EDGE,
  MAX_OUTPUT_EDGE,
  applyDrawPlan,
  buildDrawPlan,
  clampCrop,
  decodeImage,
  fitCropToAspect,
  isImageError,
  flipEdit,
  getDisplaySize,
  getOutputSize,
  pickOutputMime,
  pickOutputQuality,
  renderEditedImage,
  resolveAspect,
  resizeCrop,
  rotateEdit,
  type AspectPresetId,
  type CropHandle,
  type DecodedImage,
  type ImageEdit,
  type ImageErrorCode,
} from '@/lib/image'
import { cn } from '@/lib/utils'

export type ImageEditorDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  /** Source image. Decoded only while the dialog is open. */
  file: File | null
  /** Reject outputs larger than this (bytes). */
  maxOutputBytes?: number
  onApply: (file: File) => void | Promise<void>
  onError?: (message: string) => void
}

type EditorStatus = 'loading' | 'ready' | 'applying' | 'error'

type DragState = {
  mode: 'move' | 'resize'
  handle: CropHandle | null
  startX: number
  startY: number
  width: number
  height: number
  crop: ImageEdit['crop']
}

const PREVIEW_BOX_WIDTH = 720
const PREVIEW_BOX_HEIGHT = 440

const HANDLES: { id: CropHandle; className: string }[] = [
  {
    id: 'nw',
    className:
      'top-0 left-0 -translate-x-1/2 -translate-y-1/2 cursor-nwse-resize',
  },
  {
    id: 'n',
    className:
      'top-0 left-1/2 -translate-x-1/2 -translate-y-1/2 cursor-ns-resize',
  },
  {
    id: 'ne',
    className:
      'top-0 right-0 translate-x-1/2 -translate-y-1/2 cursor-nesw-resize',
  },
  {
    id: 'e',
    className:
      'top-1/2 right-0 translate-x-1/2 -translate-y-1/2 cursor-ew-resize',
  },
  {
    id: 'se',
    className:
      'right-0 bottom-0 translate-x-1/2 translate-y-1/2 cursor-nwse-resize',
  },
  {
    id: 's',
    className:
      'bottom-0 left-1/2 -translate-x-1/2 translate-y-1/2 cursor-ns-resize',
  },
  {
    id: 'sw',
    className:
      'bottom-0 left-0 -translate-x-1/2 translate-y-1/2 cursor-nesw-resize',
  },
  {
    id: 'w',
    className:
      'top-1/2 left-0 -translate-x-1/2 -translate-y-1/2 cursor-ew-resize',
  },
]

const DOWNSCALE_STEPS = [MAX_OUTPUT_EDGE, 1536, 1024, 768]

type EditorError = ImageErrorCode | 'unknown'

/** i18n keys for every failure the rasterizer can report. */
const IMAGE_ERROR_KEYS: Record<EditorError, string> = {
  unsupported: 'This browser cannot decode images',
  canvas: '2D canvas is not available',
  encode: 'Failed to encode image',
  read: 'Failed to read image',
  unknown: 'Failed to load this image',
}

function extensionForMime(mimeType: string): string {
  if (mimeType === 'image/png') return 'png'
  if (mimeType === 'image/webp') return 'webp'
  return 'jpg'
}

function buildEditedFileName(name: string | undefined, mimeType: string) {
  const base = (name ?? '').replace(/\.[^.]+$/, '') || 'image'
  return `${base}.${extensionForMime(mimeType)}`
}

/** Render the edit, shrinking the output until it fits the byte budget. */
async function renderWithinBudget(
  source: DecodedImage,
  edit: ImageEdit,
  mimeType: string,
  maxBytes?: number
) {
  const quality = pickOutputQuality(mimeType)
  let rendered = await renderEditedImage(source, edit, {
    maxEdge: DOWNSCALE_STEPS[0],
    mimeType,
    quality,
  })
  if (!maxBytes || rendered.blob.size <= maxBytes) return rendered

  for (const edge of DOWNSCALE_STEPS.slice(1)) {
    rendered = await renderEditedImage(source, edit, {
      maxEdge: edge,
      mimeType,
      quality,
    })
    if (rendered.blob.size <= maxBytes) return rendered
  }

  if (quality !== undefined) {
    rendered = await renderEditedImage(source, edit, {
      maxEdge: DOWNSCALE_STEPS[DOWNSCALE_STEPS.length - 1],
      mimeType,
      quality: 0.6,
    })
  }
  return rendered
}

export function ImageEditorDialog({
  open,
  onOpenChange,
  file,
  maxOutputBytes,
  onApply,
  onError,
}: ImageEditorDialogProps) {
  const { t } = useTranslation()
  const sourceRef = useRef<DecodedImage | null>(null)
  const canvasRef = useRef<HTMLCanvasElement | null>(null)
  const dragRef = useRef<DragState | null>(null)

  const [status, setStatus] = useState<EditorStatus>('loading')
  const [error, setError] = useState<EditorError | null>(null)
  const [edit, setEdit] = useState<ImageEdit>(IDENTITY_EDIT)
  const [aspect, setAspect] = useState<AspectPresetId>('free')
  const [dimensions, setDimensions] = useState<{
    width: number
    height: number
  } | null>(null)

  // Decode once per open; release the bitmap when the dialog closes.
  useEffect(() => {
    if (!open || !file) return
    let cancelled = false
    setStatus('loading')
    setError(null)
    setEdit(IDENTITY_EDIT)
    setAspect('free')
    setDimensions(null)

    decodeImage(file, MAX_EDIT_EDGE)
      .then((decoded) => {
        if (cancelled) {
          decoded.close()
          return
        }
        sourceRef.current?.close()
        sourceRef.current = decoded
        setDimensions({ width: decoded.width, height: decoded.height })
        setStatus('ready')
      })
      .catch((cause: unknown) => {
        if (cancelled) return
        setStatus('error')
        setError(isImageError(cause) ? cause.code : 'unknown')
      })

    return () => {
      cancelled = true
      sourceRef.current?.close()
      sourceRef.current = null
    }
  }, [open, file])

  const preview = useMemo(() => {
    if (!dimensions) return null
    const display = getDisplaySize(
      dimensions.width,
      dimensions.height,
      edit.rotation
    )
    const scale = Math.min(
      1,
      PREVIEW_BOX_WIDTH / display.width,
      PREVIEW_BOX_HEIGHT / display.height
    )
    return {
      display,
      cssWidth: Math.max(1, Math.round(display.width * scale)),
      cssHeight: Math.max(1, Math.round(display.height * scale)),
    }
  }, [dimensions, edit.rotation])

  // Redraw the preview from the decoded bitmap (never re-encodes).
  useEffect(() => {
    const source = sourceRef.current
    const canvas = canvasRef.current
    if (!source || !canvas || !preview || status === 'loading') return
    const dpr = Math.min(window.devicePixelRatio || 1, 2)
    const maxEdge = Math.max(
      1,
      Math.round(Math.max(preview.cssWidth, preview.cssHeight) * dpr)
    )
    const plan = buildDrawPlan(
      source.width,
      source.height,
      { ...edit, crop: FULL_CROP },
      maxEdge
    )
    canvas.width = plan.outputWidth
    canvas.height = plan.outputHeight
    canvas.style.width = `${preview.cssWidth}px`
    canvas.style.height = `${preview.cssHeight}px`
    const context = canvas.getContext('2d')
    if (!context) return
    context.save()
    applyDrawPlan(context, plan)
    context.drawImage(source.bitmap, 0, 0, source.width, source.height)
    context.restore()
  }, [edit, preview, status])

  const handleRotate = useCallback(
    (delta: 90 | 270) => {
      if (!dimensions) return
      let next = rotateEdit(edit, delta)
      const display = getDisplaySize(
        dimensions.width,
        dimensions.height,
        next.rotation
      )
      const ratio = resolveAspect(aspect, display.width, display.height)
      if (ratio != null) {
        next = {
          ...next,
          crop: fitCropToAspect(
            next.crop,
            ratio,
            display.width,
            display.height
          ),
        }
      }
      setEdit(next)
    },
    [aspect, dimensions, edit]
  )

  const handleAspectChange = useCallback(
    (next: AspectPresetId) => {
      setAspect(next)
      if (!dimensions) return
      const display = getDisplaySize(
        dimensions.width,
        dimensions.height,
        edit.rotation
      )
      const ratio = resolveAspect(next, display.width, display.height)
      if (ratio == null) return
      setEdit((current) => ({
        ...current,
        crop: fitCropToAspect(
          current.crop,
          ratio,
          display.width,
          display.height
        ),
      }))
    },
    [dimensions, edit.rotation]
  )

  const handlePointerDown = (event: React.PointerEvent<HTMLDivElement>) => {
    if (!preview || status !== 'ready') return
    const target = event.target as HTMLElement
    const handle = target.dataset.handle as CropHandle | undefined
    const inCrop = target.dataset.crop === 'true'
    if (!handle && !inCrop) return
    event.preventDefault()
    event.currentTarget.setPointerCapture(event.pointerId)
    const rect = event.currentTarget.getBoundingClientRect()
    dragRef.current = {
      mode: handle ? 'resize' : 'move',
      handle: handle ?? null,
      startX: event.clientX,
      startY: event.clientY,
      width: Math.max(1, rect.width),
      height: Math.max(1, rect.height),
      crop: edit.crop,
    }
  }

  const handlePointerMove = (event: React.PointerEvent<HTMLDivElement>) => {
    const drag = dragRef.current
    if (!drag || !preview) return
    const deltaX = (event.clientX - drag.startX) / drag.width
    const deltaY = (event.clientY - drag.startY) / drag.height
    if (drag.mode === 'move') {
      setEdit((current) => ({
        ...current,
        crop: clampCrop(
          {
            ...drag.crop,
            x: drag.crop.x + deltaX,
            y: drag.crop.y + deltaY,
          },
          0
        ),
      }))
      return
    }
    const ratio = resolveAspect(
      aspect,
      preview.display.width,
      preview.display.height
    )
    setEdit((current) => ({
      ...current,
      crop: resizeCrop(
        drag.crop,
        drag.handle as CropHandle,
        deltaX,
        deltaY,
        ratio,
        preview.display.width,
        preview.display.height
      ),
    }))
  }

  const handlePointerUp = (event: React.PointerEvent<HTMLDivElement>) => {
    if (!dragRef.current) return
    dragRef.current = null
    if (event.currentTarget.hasPointerCapture(event.pointerId)) {
      event.currentTarget.releasePointerCapture(event.pointerId)
    }
  }

  const handleCropKeyDown = (event: React.KeyboardEvent<HTMLDivElement>) => {
    const step = event.shiftKey ? 0.05 : 0.01
    let deltaX = 0
    let deltaY = 0
    if (event.key === 'ArrowLeft') deltaX = -step
    else if (event.key === 'ArrowRight') deltaX = step
    else if (event.key === 'ArrowUp') deltaY = -step
    else if (event.key === 'ArrowDown') deltaY = step
    else return
    event.preventDefault()
    if (event.altKey) {
      // Alt resizes from a fixed edge per axis, so the signed delta decides
      // whether the crop grows or shrinks: east for horizontal keys, south
      // for vertical keys. This keeps shrinking available from a full crop.
      const handle: CropHandle = deltaX !== 0 ? 'e' : 's'
      const ratio = preview
        ? resolveAspect(aspect, preview.display.width, preview.display.height)
        : null
      setEdit((current) => ({
        ...current,
        crop: resizeCrop(
          current.crop,
          handle,
          deltaX,
          deltaY,
          ratio,
          preview?.display.width ?? 1,
          preview?.display.height ?? 1
        ),
      }))
      return
    }
    setEdit((current) => ({
      ...current,
      crop: clampCrop(
        {
          ...current.crop,
          x: current.crop.x + deltaX,
          y: current.crop.y + deltaY,
        },
        0
      ),
    }))
  }

  const handleReset = () => {
    setEdit(IDENTITY_EDIT)
    setAspect('free')
  }

  const handleApply = async () => {
    const source = sourceRef.current
    if (!source || status !== 'ready') return
    setStatus('applying')
    try {
      const mimeType = pickOutputMime(file?.type)
      const rendered = await renderWithinBudget(
        source,
        edit,
        mimeType,
        maxOutputBytes
      )
      if (maxOutputBytes && rendered.blob.size > maxOutputBytes) {
        onError?.(t('The edited image is still larger than the size limit.'))
        setStatus('ready')
        return
      }
      const nextFile = new File(
        [rendered.blob],
        buildEditedFileName(file?.name, mimeType),
        { type: mimeType }
      )
      await onApply(nextFile)
      onOpenChange(false)
    } catch (cause) {
      onError?.(
        isImageError(cause)
          ? t(IMAGE_ERROR_KEYS[cause.code])
          : t('Failed to edit the image')
      )
      setStatus('ready')
    }
  }

  const outputSize = useMemo(() => {
    if (!dimensions) return null
    return getOutputSize(dimensions.width, dimensions.height, edit)
  }, [dimensions, edit])

  const aspectItems = useMemo(
    () =>
      ASPECT_PRESETS.map((preset) => ({
        value: preset.id,
        label:
          preset.id === 'free'
            ? t('Free crop')
            : preset.id === 'original'
              ? t('Original image')
              : preset.id,
      })),
    [t]
  )

  const ready = status === 'ready'
  const busy = status === 'applying' || status === 'loading'
  // Frame-only clamp: a locked ratio may legitimately need a side below the
  // minimum, and the overlay must match what `buildDrawPlan` renders.
  const crop = clampCrop(edit.crop, 0)

  return (
    <Dialog
      contentClassName='sm:max-w-3xl'
      description={
        outputSize
          ? t('Output size: {{width}} × {{height}}', {
              width: outputSize.width,
              height: outputSize.height,
            })
          : t('Rotate, flip or crop the image before sending it.')
      }
      footer={
        <>
          <Button
            disabled={status === 'applying'}
            onClick={() => onOpenChange(false)}
            type='button'
            variant='outline'
          >
            {t('Cancel')}
          </Button>
          <Button disabled={!ready} onClick={handleApply} type='button'>
            {busy && status === 'applying' ? (
              <Loader2Icon aria-hidden className='animate-spin' />
            ) : null}
            {status === 'applying' ? t('Applying...') : t('Apply')}
          </Button>
        </>
      }
      onOpenChange={(next) => {
        if (status === 'applying') return
        onOpenChange(next)
      }}
      open={open}
      showCloseButton={status !== 'applying'}
      title={t('Edit image')}
    >
      <div className='bg-muted/40 relative flex min-h-64 items-center justify-center overflow-hidden rounded-lg border'>
        {status === 'loading' && (
          <Loader2Icon
            aria-hidden
            className='text-muted-foreground size-6 animate-spin'
          />
        )}
        {status === 'error' && (
          <p className='text-destructive px-4 text-sm'>
            {t(IMAGE_ERROR_KEYS[error ?? 'unknown'])}
          </p>
        )}
        <div
          className={cn(
            'relative overflow-hidden',
            status === 'loading' || status === 'error' ? 'hidden' : ''
          )}
          style={{
            width: preview?.cssWidth,
            height: preview?.cssHeight,
          }}
        >
          <canvas className='block' ref={canvasRef} />
          {preview && (
            <div
              aria-label={t('Crop area')}
              className='absolute inset-0 touch-none outline-none select-none'
              onKeyDown={handleCropKeyDown}
              onPointerDown={handlePointerDown}
              onPointerMove={handlePointerMove}
              onPointerUp={handlePointerUp}
              onPointerCancel={handlePointerUp}
              role='application'
              tabIndex={0}
            >
              <div
                className='absolute cursor-move border border-white/90'
                data-crop='true'
                style={{
                  left: `${crop.x * 100}%`,
                  top: `${crop.y * 100}%`,
                  width: `${crop.w * 100}%`,
                  height: `${crop.h * 100}%`,
                  boxShadow: '0 0 0 9999px rgba(0, 0, 0, 0.55)',
                }}
              >
                {HANDLES.map((handle) => (
                  <div
                    aria-hidden
                    className={cn(
                      'bg-background border-primary absolute size-3 rounded-sm border',
                      handle.className
                    )}
                    data-handle={handle.id}
                    key={handle.id}
                  />
                ))}
              </div>
            </div>
          )}
        </div>
      </div>

      <div className='flex flex-wrap items-center gap-2'>
        <Button
          aria-label={t('Rotate left')}
          disabled={!ready}
          onClick={() => handleRotate(270)}
          size='sm'
          type='button'
          variant='outline'
        >
          <RotateCcwIcon />
          {t('Rotate left')}
        </Button>
        <Button
          aria-label={t('Rotate right')}
          disabled={!ready}
          onClick={() => handleRotate(90)}
          size='sm'
          type='button'
          variant='outline'
        >
          <RotateCwIcon />
          {t('Rotate right')}
        </Button>
        <Button
          aria-label={t('Flip horizontal')}
          disabled={!ready}
          onClick={() => setEdit((current) => flipEdit(current, 'h'))}
          size='sm'
          type='button'
          variant='outline'
        >
          <FlipHorizontal2Icon />
          {t('Flip horizontal')}
        </Button>
        <Button
          aria-label={t('Flip vertical')}
          disabled={!ready}
          onClick={() => setEdit((current) => flipEdit(current, 'v'))}
          size='sm'
          type='button'
          variant='outline'
        >
          <FlipVertical2Icon />
          {t('Flip vertical')}
        </Button>
        <Select
          items={aspectItems}
          onValueChange={(value) => {
            if (value) handleAspectChange(value as AspectPresetId)
          }}
          value={aspect}
        >
          <SelectTrigger
            aria-label={t('Aspect ratio')}
            className='min-w-24'
            disabled={!ready}
            size='sm'
          >
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {aspectItems.map((item) => (
              <SelectItem key={item.value} value={item.value}>
                {item.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <Button
          aria-label={t('Reset')}
          disabled={!ready}
          onClick={handleReset}
          size='sm'
          type='button'
          variant='ghost'
        >
          <Undo2Icon />
          {t('Reset')}
        </Button>
      </div>

      <p className='text-muted-foreground text-xs'>
        {t(
          'Arrow keys move the crop. Hold Alt to resize it and Shift for larger steps.'
        )}
      </p>
    </Dialog>
  )
}
