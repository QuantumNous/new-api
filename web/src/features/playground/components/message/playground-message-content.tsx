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
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import {
  CodeBlock,
  CodeBlockCopyButton,
} from '@/components/ai-elements/code-block'
import { Loader } from '@/components/ai-elements/loader'
import { MessageContent } from '@/components/ai-elements/message'
import {
  Reasoning,
  ReasoningContent,
  ReasoningTrigger,
} from '@/components/ai-elements/reasoning'
import { Response } from '@/components/ai-elements/response'
import { Shimmer } from '@/components/ai-elements/shimmer'
import {
  Source,
  Sources,
  SourcesContent,
  SourcesTrigger,
} from '@/components/ai-elements/sources'
import { Skeleton } from '@/components/ui/skeleton'
import { cn } from '@/lib/utils'

import { MAX_IMAGE_COUNT, MESSAGE_STATUS } from '../../constants'
import {
  getMessageAlignmentClass,
  getMessageContentState,
  isErrorMessage,
  type MessageAlignment,
} from '../../lib'
import { getMessageContentStyles } from '../../lib/message/message-styles'
import type { Message } from '../../types'
import { MessageError } from './message-error'
import { MessageMetadata } from './message-metadata'
import { PlaygroundGeneratedImages } from './playground-generated-images'

// Stable placeholder keys for the pending image grid.
const IMAGE_SKELETON_KEYS = Array.from(
  { length: MAX_IMAGE_COUNT },
  (_, slot) => `image-slot-${slot + 1}`
)

type PlaygroundMessageContentProps = {
  actions: ReactNode
  alignment: MessageAlignment
  errorActions?: ReactNode
  isSourceVisible?: boolean
  message: Message
  onImageExpired?: (imageId: string) => void
  versionContent: string
}

export function PlaygroundMessageContent({
  actions,
  alignment,
  errorActions,
  isSourceVisible = false,
  message,
  onImageExpired,
  versionContent,
}: PlaygroundMessageContentProps) {
  const { t } = useTranslation()
  const {
    displayContent,
    hasReasoning,
    hasSources,
    isAssistant,
    reasoningContent,
    showLoader,
    showMessageContent,
    sources,
  } = getMessageContentState(message, versionContent)
  const isError = isErrorMessage(message)
  const hasImages = Boolean(message.images?.length)
  const isMessageFinal =
    message.status !== MESSAGE_STATUS.LOADING &&
    message.status !== MESSAGE_STATUS.STREAMING
  const generatedImages = message.generatedImages ?? []
  const hasGeneratedImages = generatedImages.length > 0
  const imageCount = message.imageCount ?? 0
  const isImageGenerationPending =
    isAssistant && !isMessageFinal && imageCount > 0 && !hasGeneratedImages
  const showImageExpiredHint =
    isAssistant &&
    isMessageFinal &&
    !isError &&
    imageCount > 0 &&
    !hasGeneratedImages

  return (
    <div
      className={cn(
        'flex w-full min-w-0 flex-col',
        getMessageAlignmentClass(alignment)
      )}
    >
      {hasSources && (
        <Sources>
          <SourcesTrigger count={sources.length} />
          <SourcesContent>
            {sources.map((source) => (
              <Source
                href={source.href}
                key={`${source.href}-${source.title}`}
                title={source.title}
              />
            ))}
          </SourcesContent>
        </Sources>
      )}

      {hasReasoning && (
        <Reasoning
          defaultOpen
          duration={message.reasoning?.duration}
          isStreaming={message.isReasoningStreaming}
        >
          <ReasoningTrigger />
          <ReasoningContent>{reasoningContent}</ReasoningContent>
        </Reasoning>
      )}

      {hasImages && (
        <div className='mb-2 flex flex-wrap gap-2'>
          {message.images?.map((image) => (
            <img
              alt={image.name ?? t('Image')}
              className='border-border size-28 rounded-lg border object-cover'
              key={image.id}
              src={image.previewUrl ?? image.dataUrl}
            />
          ))}
        </div>
      )}

      {hasGeneratedImages && (
        <PlaygroundGeneratedImages
          images={generatedImages}
          onImageExpired={onImageExpired}
        />
      )}

      {isImageGenerationPending && (
        <div className='mb-2 grid w-full grid-cols-2 gap-2 sm:grid-cols-3'>
          {IMAGE_SKELETON_KEYS.slice(0, imageCount).map((slotKey) => (
            <Skeleton
              className='aspect-square w-full rounded-xl'
              key={slotKey}
            />
          ))}
        </div>
      )}

      {showImageExpiredHint && (
        <p className='text-muted-foreground mb-2 text-sm'>
          {t(
            'Image links expire after a while. Regenerate to view the image again.'
          )}
        </p>
      )}

      {showLoader && (
        <div className='flex items-center gap-2 py-2'>
          <Loader />
          <Shimmer className='text-sm' duration={1}>
            {isImageGenerationPending
              ? t('Generating image...')
              : t('Responding...')}
          </Shimmer>
        </div>
      )}

      {isError && (
        <>
          <MessageError message={message} className='mb-2' />
          <MessageMetadata alignment={alignment} message={message} />
          {errorActions}
        </>
      )}

      {!isError &&
        (showMessageContent ||
          hasImages ||
          hasGeneratedImages ||
          showImageExpiredHint) && (
          <>
            {showMessageContent &&
              (isSourceVisible ? (
                <CodeBlock
                  code={versionContent}
                  className='my-0 group-[.is-assistant]:w-full group-[.is-assistant]:max-w-[78ch]'
                  collapsedLines={24}
                  defaultCollapsed={false}
                  language='markdown'
                  maxExpandedLines={48}
                  showLineNumbers
                  showToolbar
                  title={t('Raw response')}
                >
                  <CodeBlockCopyButton />
                </CodeBlock>
              ) : (
                <MessageContent
                  variant='flat'
                  className={cn(getMessageContentStyles())}
                >
                  <Response final={isMessageFinal}>{displayContent}</Response>
                </MessageContent>
              ))}
            <MessageMetadata alignment={alignment} message={message} />
            {actions}
          </>
        )}
    </div>
  )
}
