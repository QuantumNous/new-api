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
import { useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import {
  PromptInput,
  PromptInputAttachments,
  PromptInputFooter,
  PromptInputHeader,
  PromptInputTextarea,
  type PromptInputMessage,
} from '@/components/ai-elements/prompt-input'

import { PLAYGROUND_MODES } from '../../constants'
import {
  MAX_PLAYGROUND_IMAGE_BYTES,
  MAX_PLAYGROUND_IMAGE_FILES,
  getSubmittableInputText,
  toMessageImages,
} from '../../lib'
import type {
  ModelOption,
  GroupOption,
  ParameterEnabled,
  PlaygroundConfig,
  MessageImage,
} from '../../types'
import { PlaygroundAttachment } from './playground-attachment'
import { PlaygroundInputControls } from './playground-input-controls'
import { PlaygroundInputTools } from './playground-input-tools'

interface PlaygroundInputProps {
  config: PlaygroundConfig
  onSubmit: (text: string, images?: MessageImage[]) => void
  onStop?: () => void
  disabled?: boolean
  isGenerating?: boolean
  models: ModelOption[]
  modelValue: string
  onModelChange: (value: string) => void
  isModelLoading?: boolean
  groups: GroupOption[]
  groupValue: string
  onGroupChange: (value: string) => void
  hasMessages?: boolean
  onConfigChange: <K extends keyof PlaygroundConfig>(
    key: K,
    value: PlaygroundConfig[K]
  ) => void
  onClearMessages?: () => void
  onParameterEnabledChange: (
    key: keyof ParameterEnabled,
    value: boolean
  ) => void
  parameterEnabled: ParameterEnabled
}

export function PlaygroundInput({
  config,
  onSubmit,
  onStop,
  disabled,
  isGenerating,
  models,
  modelValue,
  onModelChange,
  isModelLoading = false,
  groups,
  groupValue,
  onGroupChange,
  hasMessages = false,
  onConfigChange,
  onClearMessages,
  onParameterEnabledChange,
  parameterEnabled,
}: PlaygroundInputProps) {
  const { t } = useTranslation()
  const [text, setText] = useState('')
  const lastSubmittedTextRef = useRef('')
  const isImageMode = config.mode === PLAYGROUND_MODES.IMAGE
  const showImageModelHint =
    isImageMode && !isModelLoading && models.length === 0

  const handleSubmit = (message: PromptInputMessage) => {
    // Image generation takes its prompt from the text only.
    const images = isImageMode ? [] : toMessageImages(message.files)
    const submittableText = getSubmittableInputText(
      message,
      disabled,
      images.length > 0
    )

    if (submittableText === null) return

    lastSubmittedTextRef.current = submittableText
    onSubmit(submittableText, images)
    setText('')
  }

  const handleStop = () => {
    // Do not overwrite a newer draft the user typed while the image request
    // was in flight.
    if (text === '' && lastSubmittedTextRef.current) {
      setText(lastSubmittedTextRef.current)
    }
    onStop?.()
  }

  return (
    <div className='grid shrink-0 gap-4 px-1 md:pb-4'>
      {showImageModelHint && (
        <p className='text-muted-foreground px-1 text-xs'>
          {t(
            'No image models are available in this group. Please switch groups.'
          )}
        </p>
      )}
      <PromptInput
        accept='image/*'
        className='relative'
        maxFiles={MAX_PLAYGROUND_IMAGE_FILES}
        maxFileSize={MAX_PLAYGROUND_IMAGE_BYTES}
        multiple
        onError={(error) => toast.error(error.message)}
        groupClassName='bg-background/95 dark:bg-background/80 border-border/70 shadow-[0_18px_60px_-32px_rgba(0,0,0,0.65)] ring-1 ring-foreground/5 rounded-xl overflow-hidden transition-all duration-200 focus-within:border-primary/45 focus-within:ring-primary/15 focus-within:shadow-[0_22px_70px_-34px_rgba(0,0,0,0.75)]'
        onSubmit={handleSubmit}
      >
        {!isImageMode && (
          <PromptInputHeader className='px-3 pt-3 empty:hidden'>
            <PromptInputAttachments>
              {(attachment) => <PlaygroundAttachment data={attachment} />}
            </PromptInputAttachments>
          </PromptInputHeader>
        )}

        <PromptInputTextarea
          autoComplete='off'
          autoCorrect='off'
          autoCapitalize='off'
          spellCheck={false}
          className='min-h-20 px-5 pt-4 pb-3 leading-7 md:min-h-24 md:text-base'
          disabled={disabled && !isImageMode}
          onChange={(event) => setText(event.target.value)}
          submitDisabled={Boolean(disabled)}
          placeholder={
            isImageMode
              ? t('Describe the image you want to generate')
              : t('Ask anything')
          }
          value={text}
        />

        <PromptInputFooter className='border-border/60 bg-muted/20 dark:bg-muted/10 border-t px-3 py-2.5 backdrop-blur'>
          <PlaygroundInputControls
            disabled={disabled}
            groups={groups}
            groupValue={groupValue}
            isGenerating={isGenerating}
            isModelLoading={isModelLoading}
            mode={config.mode}
            models={models}
            modelValue={modelValue}
            onGroupChange={onGroupChange}
            onModelChange={onModelChange}
            onStop={handleStop}
            text={text}
            tools={
              <PlaygroundInputTools
                config={config}
                disabled={disabled}
                hasMessages={hasMessages}
                onConfigChange={onConfigChange}
                onClearMessages={onClearMessages}
                onParameterEnabledChange={onParameterEnabledChange}
                parameterEnabled={parameterEnabled}
              />
            }
          />
        </PromptInputFooter>
      </PromptInput>
    </div>
  )
}
