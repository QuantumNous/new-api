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
import { DownloadIcon, ExternalLinkIcon, ImageOffIcon } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Loader } from '@/components/ai-elements/loader'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogTitle,
} from '@/components/ui/dialog'
import { cn } from '@/lib/utils'

import { parseImageSize } from '../../lib'
import type { GeneratedImage } from '../../types'

type PlaygroundGeneratedImagesProps = {
  images: GeneratedImage[]
  onImageExpired?: (imageId: string) => void
}

type ImageTileStatus = 'loading' | 'loaded' | 'expired'

function getInitialAspectRatio(image: GeneratedImage): number | null {
  if (!image.size) return null
  const parsed = parseImageSize(image.size)
  if (!parsed) return null
  return parsed.width / parsed.height
}

/**
 * One generated image tile.
 *
 * The tile owns the layout (`w-full` inside a `w-full` grid) because generated
 * images are remote URLs: until the bytes arrive the `<img>` has no intrinsic
 * size, and a content-sized grid would collapse the tile to a few pixels — the
 * image would look like it never rendered even though the generation succeeded.
 *
 * The tile adopts the requested size's aspect ratio immediately when the
 * request recorded one, and otherwise falls back to a square placeholder until
 * the bytes arrive; once loaded it uses the real `naturalWidth / naturalHeight`
 * so a 4:3 or 9:16 output shows as such in the conversation.
 *
 * The bytes are fetched on render; when the link no longer resolves the tile
 * flips to the expired state and the message records the dead link so the next
 * visit does not retry it.
 */
function GeneratedImageTile({
  image,
  onPreview,
  onExpired,
}: {
  image: GeneratedImage
  onPreview: (image: GeneratedImage) => void
  onExpired?: (imageId: string) => void
}) {
  const { t } = useTranslation()
  const [status, setStatus] = useState<ImageTileStatus>(
    image.expired ? 'expired' : 'loading'
  )
  const isExpired = image.expired === true || status === 'expired'
  // Falls back to null (square placeholder) when the request size is unknown.
  const [aspectRatio, setAspectRatio] = useState<number | null>(() =>
    getInitialAspectRatio(image)
  )

  return (
    <button
      aria-label={isExpired ? t('Expired') : t('Preview')}
      className={cn(
        'group border-border bg-muted focus-visible:ring-ring relative w-full overflow-hidden rounded-xl border transition-shadow focus-visible:ring-2 focus-visible:outline-none',
        aspectRatio === null && 'aspect-square',
        isExpired ? 'cursor-default' : 'cursor-zoom-in hover:shadow-md'
      )}
      disabled={isExpired}
      onClick={() => onPreview(image)}
      style={aspectRatio === null ? undefined : { aspectRatio }}
      title={image.revisedPrompt}
      type='button'
    >
      {!isExpired && (
        <img
          alt={image.revisedPrompt ?? t('Generated image')}
          className={cn(
            'size-full object-cover',
            status === 'loaded' ? 'opacity-100' : 'opacity-0'
          )}
          loading='lazy'
          onError={() => {
            setStatus('expired')
            onExpired?.(image.id)
          }}
          onLoad={(event) => {
            setStatus('loaded')
            const { naturalHeight, naturalWidth } = event.currentTarget
            if (naturalWidth > 0 && naturalHeight > 0) {
              setAspectRatio(naturalWidth / naturalHeight)
            }
          }}
          src={image.url}
        />
      )}
      {!isExpired && status === 'loading' && (
        <span
          aria-hidden='true'
          className='absolute inset-0 flex items-center justify-center'
        >
          <Loader />
        </span>
      )}
      {isExpired && (
        <span className='text-muted-foreground absolute inset-0 flex flex-col items-center justify-center gap-1 p-2 text-center text-xs'>
          <ImageOffIcon aria-hidden='true' className='size-4' />
          <span>{t('Expired')}</span>
        </span>
      )}
    </button>
  )
}

export function PlaygroundGeneratedImages({
  images,
  onImageExpired,
}: PlaygroundGeneratedImagesProps) {
  const { t } = useTranslation()
  const [previewImage, setPreviewImage] = useState<GeneratedImage | null>(null)

  return (
    <>
      <div className='mb-2 grid w-full grid-cols-2 items-start gap-2 sm:grid-cols-3'>
        {images.map((image) => (
          <GeneratedImageTile
            image={image}
            key={image.id}
            onExpired={onImageExpired}
            onPreview={setPreviewImage}
          />
        ))}
      </div>

      <Dialog
        onOpenChange={(open) => {
          if (!open) setPreviewImage(null)
        }}
        open={previewImage !== null}
      >
        <DialogContent className='sm:max-w-3xl'>
          <DialogTitle>{t('Generated image')}</DialogTitle>
          {previewImage && (
            <>
              <img
                alt={previewImage.revisedPrompt ?? t('Generated image')}
                className='bg-muted max-h-[70vh] w-full rounded-lg object-contain'
                onError={() => setPreviewImage(null)}
                src={previewImage.url}
              />
              <DialogFooter>
                <Button
                  render={
                    <a
                      href={previewImage.url}
                      rel='noreferrer'
                      target='_blank'
                    />
                  }
                  size='sm'
                  variant='outline'
                >
                  <ExternalLinkIcon size={14} />
                  {t('Open in new tab')}
                </Button>
                <Button
                  render={<a download href={previewImage.url} />}
                  size='sm'
                  variant='outline'
                >
                  <DownloadIcon size={14} />
                  {t('Download')}
                </Button>
              </DialogFooter>
            </>
          )}
        </DialogContent>
      </Dialog>
    </>
  )
}
